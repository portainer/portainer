package kubernetes

import (
	"sync"

	portainer "github.com/portainer/portainer/api"
	endpointsutils "github.com/portainer/portainer/pkg/endpoints"

	"github.com/Masterminds/semver/v3"
	"github.com/rs/zerolog/log"
)

// IdentityAgentVersion is the first agent that refuses a Kubernetes request
// carrying neither a user's service account token nor a signed privileged
// reason. Older agents act as their own service account on such a request.
const IdentityAgentVersion = "2.45.5"

var identityAgents = semver.MustParse(IdentityAgentVersion + "-0")

// OldAgentWarnings warns about each environment whose agent predates
// IdentityAgentVersion, once per server run.
type OldAgentWarnings struct {
	// warned holds the IDs of environments already warned about.
	warned sync.Map
}

// Warn logs a warning the first time it sees endpoint with an agent older
// than IdentityAgentVersion. agentVersion is passed separately because the EE
// endpoint stores the agent version in its own field, not in endpoint.Agent.
func (warnings *OldAgentWarnings) Warn(endpoint *portainer.Endpoint, agentVersion string) {
	if !warnings.firstSight(endpoint, agentVersion) {
		return
	}

	log.Warn().
		Str("endpoint", endpoint.Name).
		Str("agent_version", agentVersion).
		Str("needed_version", IdentityAgentVersion).
		Msg("this environment's agent acts as its own cluster-admin service account on any request without a user token; upgrade the agent")
}

// firstSight reports whether endpoint's agent predates IdentityAgentVersion
// and has not been reported before.
func (warnings *OldAgentWarnings) firstSight(endpoint *portainer.Endpoint, agentVersion string) bool {
	if !endpointsutils.IsStandardEdgeEndpoint(endpoint) && !endpointsutils.IsRegularAgentEndpoint(endpoint) {
		return false
	}

	version, err := semver.NewVersion(agentVersion)
	if err != nil || !version.LessThan(identityAgents) {
		return false
	}

	_, warned := warnings.warned.LoadOrStore(endpoint.ID, struct{}{})

	return !warned
}
