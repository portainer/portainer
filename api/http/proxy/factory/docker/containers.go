package docker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/docker"
	"github.com/portainer/portainer/api/docker/consts"
	"github.com/portainer/portainer/api/http/proxy/factory/utils"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/api/stacks/stackutils"

	"github.com/docker/docker/client"
	"github.com/segmentio/encoding/json"
)

const containerObjectIdentifier = "Id"

var (
	ErrPrivilegedModeForbidden        = errors.New("forbidden to use privileged mode")
	ErrPIDHostNamespaceForbidden      = errors.New("forbidden to use pid host namespace")
	ErrDeviceMappingForbidden         = errors.New("forbidden to use device mapping")
	ErrSysCtlSettingsForbidden        = errors.New("forbidden to use sysctl settings")
	ErrSecurityOptSettingsForbidden   = errors.New("forbidden to use security-opt settings")
	ErrContainerCapabilitiesForbidden = errors.New("forbidden to use container capabilities")
	ErrBindMountsForbidden            = errors.New("forbidden to use bind mounts")
	ErrNetworkAccessForbidden         = stackutils.ErrNetworkAccessForbidden
)

type PartialMount struct {
	Type          string `json:"Type"`
	Source        string `json:"Source"`
	VolumeOptions *struct {
		DriverConfig *struct {
			Name    string            `json:"Name"`
			Options map[string]string `json:"Options"`
		} `json:"DriverConfig"`
	} `json:"VolumeOptions"`
}

type PartialEndpointSettings struct {
	NetworkID string `json:"NetworkID"`
}

func ReferencedContainerNetworkNames(networkMode string, endpointsConfig map[string]PartialEndpointSettings) []string {
	candidates := []string{networkMode}
	for name, settings := range endpointsConfig {
		candidates = append(candidates, name, settings.NetworkID)
	}

	return stackutils.ReferencedNetworkNames(candidates)
}

func referencedVolumeNames(binds []string, mounts []PartialMount) []string {
	var names []string

	for _, bind := range binds {
		if docker.IsBindPath(bind) {
			continue
		}

		source, _, _ := strings.Cut(bind, ":")
		if source != "" {
			names = append(names, source)
		}
	}

	for _, mount := range mounts {
		if mount.Source == "" || strings.EqualFold(mount.Type, "bind") {
			continue
		}

		names = append(names, mount.Source)
	}

	return names
}

func CheckContainerBindMountRestrictions(ctx context.Context, binds, volumesFrom []string, mounts []PartialMount, getClient func() (*client.Client, error)) error {
	if len(volumesFrom) > 0 {
		return ErrBindMountsForbidden
	}

	if slices.ContainsFunc(binds, docker.IsBindPath) {
		return ErrBindMountsForbidden
	}

	for _, mount := range mounts {
		descriptor := docker.MountDescriptor{Type: mount.Type}
		if mount.VolumeOptions != nil && mount.VolumeOptions.DriverConfig != nil {
			descriptor.Driver = mount.VolumeOptions.DriverConfig.Name
			descriptor.DriverOpts = mount.VolumeOptions.DriverConfig.Options
		}

		if docker.IsBindMount(descriptor) {
			return ErrBindMountsForbidden
		}
	}

	referencedVolumes := referencedVolumeNames(binds, mounts)
	if len(referencedVolumes) == 0 {
		return nil
	}

	cli, err := getClient()
	if err != nil {
		return err
	}
	defer logs.CloseAndLogErr(cli)

	for _, name := range referencedVolumes {
		isBind, err := docker.InspectVolumeIsBindMount(ctx, cli, name)
		if err != nil {
			return err
		}

		if isBind {
			return ErrBindMountsForbidden
		}
	}

	return nil
}

func getInheritedResourceControlFromContainerLabels(dockerClient *client.Client, endpointID portainer.EndpointID, containerID string, resourceControls []portainer.ResourceControl) (*portainer.ResourceControl, error) {
	container, err := dockerClient.ContainerInspect(context.Background(), containerID)
	if err != nil {
		return nil, err
	}

	serviceName := container.Config.Labels[consts.SwarmServiceIDLabel]
	if serviceName != "" {
		serviceResourceControl := authorization.GetResourceControlByResourceIDAndType(serviceName, portainer.ServiceResourceControl, resourceControls)
		if serviceResourceControl != nil {
			return serviceResourceControl, nil
		}
	}

	stackResourceID := getStackResourceIDFromLabels(container.Config.Labels, endpointID)
	if stackResourceID != "" {
		return authorization.GetResourceControlByResourceIDAndType(stackResourceID, portainer.StackResourceControl, resourceControls), nil
	}

	return nil, nil
}

// containerListOperation extracts the response as a JSON array, loop through the containers array
// decorate and/or filter the containers based on resource controls before rewriting the response.
func (transport *Transport) containerListOperation(response *http.Response, executor *operationExecutor) error {
	// ContainerList response is a JSON array
	// https://docs.docker.com/engine/api/v1.28/#operation/ContainerList
	responseArray, err := utils.GetResponseAsJSONArray(response)
	if err != nil {
		return err
	}

	resourceOperationParameters := &resourceOperationParameters{
		resourceIdentifierAttribute: containerObjectIdentifier,
		resourceType:                portainer.ContainerResourceControl,
		labelsObjectSelector:        selectorContainerLabelsFromContainerListOperation,
	}

	responseArray, err = transport.applyAccessControlOnResourceList(resourceOperationParameters, responseArray, executor)
	if err != nil {
		return err
	}

	if executor.labelBlackList != nil {
		responseArray, err = filterContainersWithBlackListedLabels(responseArray, executor.labelBlackList)
		if err != nil {
			return err
		}
	}

	responseArray, err = transport.applyPortainerContainers(responseArray)
	if err != nil {
		return err
	}

	return utils.RewriteResponse(response, responseArray, http.StatusOK)
}

// containerInspectOperation extracts the response as a JSON object, verify that the user
// has access to the container based on resource control and either rewrite an access denied response or a decorated container.
func (transport *Transport) containerInspectOperation(response *http.Response, executor *operationExecutor) error {
	// ContainerInspect response is a JSON object
	// https://docs.docker.com/engine/api/v1.28/#operation/ContainerInspect
	responseObject, err := utils.GetResponseAsJSONObject(response)
	if err != nil {
		return err
	}

	resourceOperationParameters := &resourceOperationParameters{
		resourceIdentifierAttribute: containerObjectIdentifier,
		resourceType:                portainer.ContainerResourceControl,
		labelsObjectSelector:        selectorContainerLabelsFromContainerInspectOperation,
	}

	responseObject, _ = transport.applyPortainerContainer(responseObject)

	return transport.applyAccessControlOnResource(resourceOperationParameters, responseObject, response, executor)
}

// selectorContainerLabelsFromContainerInspectOperation retrieve the labels object associated to the container object.
// This selector is specific to the containerInspect Docker operation.
// Labels are available under the "Config.Labels" property.
// API schema reference: https://docs.docker.com/engine/api/v1.28/#operation/ContainerInspect
func selectorContainerLabelsFromContainerInspectOperation(responseObject map[string]any) map[string]any {
	containerConfigObject := utils.GetJSONObject(responseObject, "Config")
	if containerConfigObject != nil {
		containerLabelsObject := utils.GetJSONObject(containerConfigObject, "Labels")

		return containerLabelsObject
	}

	return nil
}

// selectorContainerLabelsFromContainerListOperation retrieve the labels object associated to the container object.
// This selector is specific to the containerList Docker operation.
// Labels are available under the "Labels" property.
// API schema reference: https://docs.docker.com/engine/api/v1.28/#operation/ContainerList
func selectorContainerLabelsFromContainerListOperation(responseObject map[string]any) map[string]any {
	containerLabelsObject := utils.GetJSONObject(responseObject, "Labels")

	return containerLabelsObject
}

// filterContainersWithLabels loops through a list of containers, and filters containers that do not contains
// any labels in the labels black list.
func filterContainersWithBlackListedLabels(containerData []any, labelBlackList []portainer.Pair) ([]any, error) {
	filteredContainerData := make([]any, 0)

	for _, container := range containerData {
		containerObject := container.(map[string]any)

		containerLabels := selectorContainerLabelsFromContainerListOperation(containerObject)

		if containerHasBlackListedLabel(containerLabels, labelBlackList) {
			continue
		}

		filteredContainerData = append(filteredContainerData, containerObject)
	}

	return filteredContainerData, nil
}

func containerHasBlackListedLabel(containerLabels map[string]any, labelBlackList []portainer.Pair) bool {
	for key, value := range containerLabels {
		labelName := key
		labelValue := value.(string)

		for _, blackListedLabel := range labelBlackList {
			if blackListedLabel.Name == labelName && blackListedLabel.Value == labelValue {
				return true
			}
		}
	}

	return false
}

// CheckPrivilegedModeRestriction returns ErrPrivilegedModeForbidden when a regular user
// requests privileged mode on an environment that does not allow it for regular users.
// It applies to both container creation and exec creation.
func CheckPrivilegedModeRestriction(securitySettings *portainer.EndpointSecuritySettings, privileged bool) error {
	if privileged && !securitySettings.AllowPrivilegedModeForRegularUsers {
		return ErrPrivilegedModeForbidden
	}

	return nil
}

func (transport *Transport) decorateContainerCreationOperation(request *http.Request, resourceIdentifierAttribute string, resourceType portainer.ResourceControlType) (*http.Response, error) {
	type PartialContainer struct {
		HostConfig struct {
			Privileged        bool           `json:"Privileged"`
			PidMode           string         `json:"PidMode"`
			Devices           []any          `json:"Devices"`
			DeviceCgroupRules []string       `json:"DeviceCgroupRules"`
			DeviceRequests    []any          `json:"DeviceRequests"`
			Sysctls           map[string]any `json:"Sysctls"`
			SecurityOpt       []string       `json:"SecurityOpt"`
			MaskedPaths       []string       `json:"MaskedPaths"`
			ReadonlyPaths     []string       `json:"ReadonlyPaths"`
			CapAdd            []string       `json:"CapAdd"`
			CapDrop           []string       `json:"CapDrop"`
			Binds             []string       `json:"Binds"`
			VolumesFrom       []string       `json:"VolumesFrom"`
			Mounts            []PartialMount `json:"Mounts"`
			NetworkMode       string         `json:"NetworkMode"`
		} `json:"HostConfig"`
		NetworkingConfig struct {
			EndpointsConfig map[string]PartialEndpointSettings `json:"EndpointsConfig"`
		} `json:"NetworkingConfig"`
	}

	forbiddenResponse := &http.Response{
		StatusCode: http.StatusForbidden,
		Body:       http.NoBody,
	}

	tokenData, err := security.RetrieveTokenData(request)
	if err != nil {
		return nil, err
	}

	isAdminOrEndpointAdmin, err := transport.isAdminOrEndpointAdmin(request)
	if err != nil {
		return nil, err
	}

	if !isAdminOrEndpointAdmin {
		securitySettings, err := transport.fetchEndpointSecuritySettings()
		if err != nil {
			return nil, err
		}

		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}

		partialContainer := &PartialContainer{}
		if err := json.Unmarshal(body, partialContainer); err != nil {
			return nil, err
		}

		if err := CheckPrivilegedModeRestriction(securitySettings, partialContainer.HostConfig.Privileged); err != nil {
			return forbiddenResponse, err
		}

		if !securitySettings.AllowHostNamespaceForRegularUsers && partialContainer.HostConfig.PidMode == "host" {
			return forbiddenResponse, ErrPIDHostNamespaceForbidden
		}

		if !securitySettings.AllowDeviceMappingForRegularUsers && (len(partialContainer.HostConfig.Devices) > 0 || len(partialContainer.HostConfig.DeviceCgroupRules) > 0 || len(partialContainer.HostConfig.DeviceRequests) > 0) {
			return forbiddenResponse, ErrDeviceMappingForbidden
		}

		if !securitySettings.AllowSysctlSettingForRegularUsers && len(partialContainer.HostConfig.Sysctls) > 0 {
			return forbiddenResponse, ErrSysCtlSettingsForbidden
		}

		// Any MaskedPaths or ReadonlyPaths list, even an empty one, replaces the daemon's default /proc masking:
		// it is what security-opt systempaths=unconfined compiles to
		if !securitySettings.AllowSecurityOptForRegularUsers && (len(partialContainer.HostConfig.SecurityOpt) > 0 || partialContainer.HostConfig.MaskedPaths != nil || partialContainer.HostConfig.ReadonlyPaths != nil) {
			return forbiddenResponse, ErrSecurityOptSettingsForbidden
		}

		if !securitySettings.AllowContainerCapabilitiesForRegularUsers && (len(partialContainer.HostConfig.CapAdd) > 0 || len(partialContainer.HostConfig.CapDrop) > 0) {
			return forbiddenResponse, ErrContainerCapabilitiesForbidden
		}

		getClient := func() (*client.Client, error) {
			agentTargetHeader := request.Header.Get(portainer.PortainerAgentTargetHeader)

			return transport.dockerClientFactory.CreateClient(transport.endpoint, agentTargetHeader, nil)
		}

		if !securitySettings.AllowBindMountsForRegularUsers {
			if err := CheckContainerBindMountRestrictions(request.Context(), partialContainer.HostConfig.Binds, partialContainer.HostConfig.VolumesFrom, partialContainer.HostConfig.Mounts, getClient); err != nil {
				if errors.Is(err, ErrBindMountsForbidden) {
					return forbiddenResponse, err
				}

				return nil, err
			}
		}

		networkNames := ReferencedContainerNetworkNames(partialContainer.HostConfig.NetworkMode, partialContainer.NetworkingConfig.EndpointsConfig)
		if err := transport.authorizeReferencedNetworks(tokenData.ID, networkNames, getClient); err != nil {
			if errors.Is(err, ErrNetworkAccessForbidden) {
				return forbiddenResponse, err
			}

			return nil, err
		}

		request.Body = io.NopCloser(bytes.NewBuffer(body))
	}

	response, err := transport.executeDockerRequest(request)
	if err != nil {
		return response, err
	}

	if response.StatusCode == http.StatusCreated || response.StatusCode == http.StatusOK {
		err = transport.decorateGenericResourceCreationResponse(response, resourceIdentifierAttribute, resourceType, tokenData.ID)
	}

	return response, err
}

func (transport *Transport) decorateExecCreationOperation(request *http.Request, containerID string) (*http.Response, error) {
	type PartialExec struct {
		Privileged bool `json:"Privileged"`
	}

	forbiddenResponse := &http.Response{
		StatusCode: http.StatusForbidden,
		Body:       http.NoBody,
	}

	isAdminOrEndpointAdmin, err := transport.isAdminOrEndpointAdmin(request)
	if err != nil {
		return nil, err
	}

	if !isAdminOrEndpointAdmin {
		securitySettings, err := transport.fetchEndpointSecuritySettings()
		if err != nil {
			return nil, err
		}

		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}

		partialExec := &PartialExec{}
		if err := json.Unmarshal(body, partialExec); err != nil {
			return nil, err
		}

		if err := CheckPrivilegedModeRestriction(securitySettings, partialExec.Privileged); err != nil {
			return forbiddenResponse, err
		}

		request.Body = io.NopCloser(bytes.NewBuffer(body))
	}

	return transport.restrictedResourceOperation(request, containerID, containerID, portainer.ContainerResourceControl, false)
}

func (transport *Transport) decorateContainerUpdateOperation(request *http.Request, containerID string) (*http.Response, error) {
	type PartialContainerUpdate struct {
		Devices []any `json:"Devices"`
	}

	forbiddenResponse := &http.Response{
		StatusCode: http.StatusForbidden,
	}

	isAdminOrEndpointAdmin, err := transport.isAdminOrEndpointAdmin(request)
	if err != nil {
		return nil, err
	}

	if isAdminOrEndpointAdmin {
		return transport.restrictedResourceOperation(request, containerID, containerID, portainer.ContainerResourceControl, false)
	}

	securitySettings, err := transport.fetchEndpointSecuritySettings()
	if err != nil {
		return nil, err
	}

	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}

	partialUpdate := &PartialContainerUpdate{}
	if err := json.Unmarshal(body, partialUpdate); err != nil {
		return nil, err
	}

	if !securitySettings.AllowDeviceMappingForRegularUsers && len(partialUpdate.Devices) > 0 {
		return forbiddenResponse, ErrDeviceMappingForbidden
	}

	request.Body = io.NopCloser(bytes.NewBuffer(body))

	return transport.restrictedResourceOperation(request, containerID, containerID, portainer.ContainerResourceControl, false)
}
