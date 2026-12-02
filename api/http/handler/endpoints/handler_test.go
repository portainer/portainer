package endpoints

import (
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/require"
)

func TestHideFields(t *testing.T) {
	t.Parallel()

	f := func(edgeID string, hideEdgeCredentials bool, expectedEdgeID, expectedEdgeKey string) {
		t.Helper()

		endpoint := &portainer.Endpoint{EdgeID: edgeID, EdgeKey: "edge-key"}

		hideFields(endpoint, hideEdgeCredentials)

		require.Equal(t, expectedEdgeID, endpoint.EdgeID)
		require.Equal(t, expectedEdgeKey, endpoint.EdgeKey)
	}

	// An unassociated environment stays unassociated
	f("", true, "", "")

	// An associated environment gets its edge ID redacted
	f("edge-id", true, hiddenEdgeID, "")

	// Unhidden credentials are preserved for an unassociated environment
	f("", false, "", "edge-key")

	// Unhidden credentials are preserved for an associated environment
	f("edge-id", false, "edge-id", "edge-key")
}
