package endpoints

import (
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/registryutils"
	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/portainer/portainer/pkg/libhttp/request"
	"github.com/portainer/portainer/pkg/libhttp/response"
)

type registryAccessPayload struct {
	UserAccessPolicies portainer.UserAccessPolicies
	TeamAccessPolicies portainer.TeamAccessPolicies
	Namespaces         []string
}

func (payload *registryAccessPayload) Validate(r *http.Request) error {
	return nil
}

// @id endpointRegistryAccess
// @summary update registry access for environment
// @description **Access policy**: authenticated
// @tags endpoints
// @security ApiKeyAuth
// @security jwt
// @accept json
// @produce json
// @param id path int true "Environment(Endpoint) identifier"
// @param registryId path int true "Registry identifier"
// @param body body registryAccessPayload true "details"
// @success 204 "Success"
// @failure 400 "Invalid request"
// @failure 403 "Permission denied"
// @failure 404 "Endpoint not found"
// @failure 500 "Server error"
// @router /endpoints/{id}/registries/{registryId} [put]
func (handler *Handler) endpointRegistryAccess(w http.ResponseWriter, r *http.Request) *httperror.HandlerError {
	endpointID, err := request.RetrieveNumericRouteVariableValue(r, "id")
	if err != nil {
		return httperror.BadRequest("Invalid environment identifier route variable", err)
	}

	registryID, err := request.RetrieveNumericRouteVariableValue(r, "registryId")
	if err != nil {
		return httperror.BadRequest("Invalid registry identifier route variable", err)
	}

	var update *registryAccessUpdate
	if err := handler.DataStore.ViewTx(func(tx dataservices.DataStoreTx) error {
		var err error
		update, err = handler.prepareRegistryAccess(tx, r, portainer.EndpointID(endpointID), portainer.RegistryID(registryID))

		return err
	}); err != nil {
		return response.TxEmptyResponse(w, err)
	}

	// Kubernetes is updated outside any transaction, because granting a registry to a new namespace can wait for
	// its default service account, and the database is only written once Kubernetes has the change
	if update.kubernetes {
		if err := handler.updateKubeAccess(update.endpoint, update.registry, update.oldNamespaces, update.newNamespaces); err != nil {
			return httperror.InternalServerError("Unable to update kube access policies", err)
		}
	}

	err = handler.DataStore.UpdateTx(func(tx dataservices.DataStoreTx) error {
		return saveRegistryAccess(tx, update)
	})

	return response.TxEmptyResponse(w, err)
}

// registryAccessUpdate is a validated change to a registry's access on one environment
type registryAccessUpdate struct {
	endpoint      *portainer.Endpoint
	registry      *portainer.Registry
	access        portainer.RegistryAccessPolicies
	kubernetes    bool
	oldNamespaces []string
	newNamespaces []string
}

// prepareRegistryAccess validates the request and works out the registry's new access on the environment,
// without changing anything
func (handler *Handler) prepareRegistryAccess(tx dataservices.DataStoreTx, r *http.Request, endpointID portainer.EndpointID, registryID portainer.RegistryID) (*registryAccessUpdate, error) {
	endpoint, err := tx.Endpoint().Endpoint(endpointID)
	if tx.IsErrObjectNotFound(err) {
		return nil, httperror.NotFound("Unable to find an environment with the specified identifier inside the database", err)
	} else if err != nil {
		return nil, httperror.InternalServerError("Unable to find an environment with the specified identifier inside the database", err)
	}

	securityContext, err := security.RetrieveRestrictedRequestContext(r)
	if err != nil {
		return nil, httperror.InternalServerError("Unable to retrieve info from request context", err)
	}

	err = handler.requestBouncer.AuthorizedEndpointOperation(r, endpoint)
	if err != nil {
		return nil, httperror.Forbidden("Permission denied to access environment", err)
	}

	if !securityContext.IsAdmin {
		return nil, httperror.Forbidden("User is not authorized", err)
	}

	registry, err := tx.Registry().Read(registryID)
	if tx.IsErrObjectNotFound(err) {
		return nil, httperror.NotFound("Unable to find an environment with the specified identifier inside the database", err)
	} else if err != nil {
		return nil, httperror.InternalServerError("Unable to find an environment with the specified identifier inside the database", err)
	}

	var payload registryAccessPayload
	err = request.DecodeAndValidateJSONPayload(r, &payload)
	if err != nil {
		return nil, httperror.BadRequest("Invalid request payload", err)
	}

	registryAccess := registry.RegistryAccesses[endpoint.ID]
	update := &registryAccessUpdate{endpoint: endpoint, registry: registry}

	if endpoint.Type == portainer.KubernetesLocalEnvironment || endpoint.Type == portainer.AgentOnKubernetesEnvironment || endpoint.Type == portainer.EdgeAgentOnKubernetesEnvironment {
		update.kubernetes = true
		update.oldNamespaces = registryAccess.Namespaces
		update.newNamespaces = payload.Namespaces
		registryAccess.Namespaces = payload.Namespaces
	} else {
		registryAccess.UserAccessPolicies = payload.UserAccessPolicies
		registryAccess.TeamAccessPolicies = payload.TeamAccessPolicies
	}

	update.access = registryAccess

	return update, nil
}

// saveRegistryAccess stores the registry's new access on the environment, rereading the registry so a change
// made to it meanwhile is kept
func saveRegistryAccess(tx dataservices.DataStoreTx, update *registryAccessUpdate) error {
	registry, err := tx.Registry().Read(update.registry.ID)
	if tx.IsErrObjectNotFound(err) {
		return httperror.NotFound("Unable to find a registry with the specified identifier inside the database", err)
	} else if err != nil {
		return httperror.InternalServerError("Unable to find a registry with the specified identifier inside the database", err)
	}

	if registry.RegistryAccesses == nil {
		registry.RegistryAccesses = portainer.RegistryAccesses{}
	}

	registry.RegistryAccesses[update.endpoint.ID] = update.access

	return tx.Registry().Update(registry.ID, registry)
}

func (handler *Handler) updateKubeAccess(endpoint *portainer.Endpoint, registry *portainer.Registry, oldNamespaces, newNamespaces []string) error {
	cli, err := handler.K8sClientFactory.GetPrivilegedKubeClient(endpoint)
	if err != nil {
		return err
	}

	return applyKubeRegistryAccess(cli, registry, oldNamespaces, newNamespaces)
}

func applyKubeRegistryAccess(cli portainer.KubeClient, registry *portainer.Registry, oldNamespaces, newNamespaces []string) error {
	oldNamespacesSet := toSet(oldNamespaces)
	newNamespacesSet := toSet(newNamespaces)

	namespacesToRemove := setDifference(oldNamespacesSet, newNamespacesSet)
	namespacesToAdd := setDifference(newNamespacesSet, oldNamespacesSet)

	for namespace := range namespacesToRemove {
		secretName := registryutils.RegistrySecretName(registry.ID)

		if err := cli.RemoveImagePullSecretFromServiceAccount(namespace, "default", secretName); err != nil {
			return err
		}

		if err := cli.DeleteRegistrySecret(registry.ID, namespace); err != nil {
			return err
		}
	}

	for namespace := range namespacesToAdd {
		secretName := registryutils.RegistrySecretName(registry.ID)

		if err := cli.CreateRegistrySecret(registry, namespace); err != nil {
			return err
		}

		if err := cli.AddImagePullSecretToServiceAccount(namespace, "default", secretName); err != nil {
			return err
		}
	}

	return nil
}

type stringSet map[string]bool

func toSet(list []string) stringSet {
	set := stringSet{}
	for _, el := range list {
		set[el] = true
	}
	return set
}

// setDifference returns the set difference tagsA - tagsB
func setDifference(setA stringSet, setB stringSet) stringSet {
	set := stringSet{}

	for el := range setA {
		if !setB[el] {
			set[el] = true
		}
	}

	return set
}
