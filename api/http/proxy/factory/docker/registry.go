package docker

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/registryutils"
	"github.com/portainer/portainer/api/logs"

	"github.com/distribution/reference"
	"github.com/segmentio/encoding/json"
)

type (
	registryAccessContext struct {
		isAdmin         bool
		user            *portainer.User
		endpointID      portainer.EndpointID
		teamMemberships []portainer.TeamMembership
		registries      []portainer.Registry
	}

	registryAuthenticationHeader struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		Serveraddress string `json:"serveraddress"`
	}

	portainerRegistryAuthenticationHeader struct {
		RegistryId *portainer.RegistryID `json:"registryId"`
	}
)

func createRegistryAuthenticationHeader(
	dataStore dataservices.DataStore,
	registryID portainer.RegistryID,
	image string,
	accessContext *registryAccessContext,
) (authenticationHeader registryAuthenticationHeader, err error) {
	if registryID == 0 { // dockerhub (anonymous)
		authenticationHeader.Serveraddress = "docker.io"

		return
	}

	// Any "custom" registry
	var matchingRegistry *portainer.Registry

	for _, registry := range accessContext.registries {
		if registry.ID == registryID &&
			(accessContext.isAdmin ||
				security.AuthorizedRegistryAccess(&registry, accessContext.user, accessContext.teamMemberships, accessContext.endpointID)) {
			matchingRegistry = &registry

			break
		}
	}

	if matchingRegistry == nil || !ImageMatchesRegistryURL(image, matchingRegistry.URL) {
		return
	}

	if err = registryutils.PrepareRegistryCredentials(dataStore, matchingRegistry); err != nil {
		return
	}

	authenticationHeader.Serveraddress = matchingRegistry.URL
	authenticationHeader.Username = matchingRegistry.Username
	authenticationHeader.Password = matchingRegistry.Password

	return
}

func ImageMatchesRegistryURL(image, registryURL string) bool {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return false
	}

	registryURL = strings.TrimPrefix(registryURL, "https://")
	registryURL = strings.TrimPrefix(registryURL, "http://")
	registryHost, registryPath, _ := strings.Cut(strings.Trim(registryURL, "/"), "/")

	if !strings.EqualFold(reference.Domain(named), registryHost) {
		return false
	}

	imagePath := reference.Path(named)

	return registryPath == "" || imagePath == registryPath || strings.HasPrefix(imagePath, registryPath+"/")
}

func ServiceSpecImage(request *http.Request) (string, error) {
	defer logs.CloseAndLogErr(request.Body)

	body, err := io.ReadAll(request.Body)
	if err != nil {
		return "", err
	}

	request.Body = io.NopCloser(bytes.NewReader(body))

	var spec partialServiceSpec
	if err := json.Unmarshal(body, &spec); err != nil {
		return "", err
	}

	return spec.TaskTemplate.ContainerSpec.Image, nil
}
