package dockerhub

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/registryutils/access"
	"github.com/portainer/portainer/api/kubernetes/cli"

	"github.com/segmentio/encoding/json"
)

const anonymousRegistryID = 0

var (
	ErrInvalidRegistryType  = errors.New("invalid registry type")
	ErrRegistryAccessDenied = errors.New("access denied to registry")
)

// statusPayload holds only the fields the agent's DockerHub rate-limit route reads,
// so no other registry secret leaves the server.
type statusPayload struct {
	Authentication bool   `json:"authentication"`
	Username       string `json:"username"`
	Password       string `json:"password"`
}

// RewriteStatusRequest turns GET <prefix>/dockerhub/{registryID} into the POST the
// agent's DockerHub rate-limit route expects, with the registry's credentials as body.
// It returns ErrRegistryAccessDenied when the user may not use the registry on the environment.
func RewriteStatusRequest(r *http.Request, dataStore dataservices.DataStore, k8sClientFactory *cli.ClientFactory, endpointID portainer.EndpointID) error {
	requestPath, registryIDString := path.Split(r.URL.Path)

	registryID, err := strconv.Atoi(registryIDString)
	if err != nil {
		return fmt.Errorf("missing registry id: %w", err)
	}

	payload, err := buildStatusPayload(r, dataStore, k8sClientFactory, endpointID, portainer.RegistryID(registryID))
	if err != nil {
		return err
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed marshaling dockerhub status payload: %w", err)
	}

	r.URL.Path = strings.TrimSuffix(requestPath, "/")
	r.Method = http.MethodPost
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))

	return nil
}

func buildStatusPayload(r *http.Request, dataStore dataservices.DataStore, k8sClientFactory *cli.ClientFactory, endpointID portainer.EndpointID, registryID portainer.RegistryID) (statusPayload, error) {
	if registryID == anonymousRegistryID {
		return statusPayload{}, nil
	}

	tokenData, err := security.RetrieveTokenData(r)
	if err != nil {
		return statusPayload{}, err
	}

	// An unknown registry is denied like an inaccessible one, so callers cannot probe for registry IDs.
	registry, err := access.GetAccessibleRegistry(dataStore, k8sClientFactory, tokenData.ID, endpointID, registryID)
	if dataStore.IsErrObjectNotFound(err) || errors.Is(err, access.ErrRegistryAccessDenied) {
		return statusPayload{}, fmt.Errorf("%w: %w", ErrRegistryAccessDenied, err)
	} else if err != nil {
		return statusPayload{}, fmt.Errorf("failed checking access to the registry: %w", err)
	}

	if registry.Type != portainer.DockerHubRegistry {
		return statusPayload{}, ErrInvalidRegistryType
	}

	return statusPayload{
		Authentication: registry.Authentication,
		Username:       registry.Username,
		Password:       registry.Password,
	}, nil
}
