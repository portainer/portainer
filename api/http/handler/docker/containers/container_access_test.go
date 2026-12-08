package containers

import (
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/docker/consts"
	"github.com/portainer/portainer/api/http/security"
	"github.com/portainer/portainer/api/internal/authorization"
	"github.com/portainer/portainer/api/stacks/stackutils"

	"github.com/stretchr/testify/require"
)

func TestContainerAccessAllowed(t *testing.T) {
	t.Parallel()

	ok, store := datastore.MustNewTestStore(t, true, false)
	require.True(t, ok)

	endpointID := portainer.EndpointID(1)
	stackName := "stack"
	stackRCID := stackutils.ResourceControlID(endpointID, stackName)

	err := store.UpdateTx(func(tx dataservices.DataStoreTx) error {
		if err := tx.ResourceControl().Create(authorization.NewAdministratorsOnlyResourceControl("admin-only", portainer.ContainerResourceControl)); err != nil {
			return err
		}

		if err := tx.ResourceControl().Create(authorization.NewPrivateResourceControl("owned", portainer.ContainerResourceControl, 2)); err != nil {
			return err
		}

		if err := tx.ResourceControl().Create(authorization.NewPublicResourceControl("public", portainer.ContainerResourceControl)); err != nil {
			return err
		}

		return tx.ResourceControl().Create(authorization.NewPrivateResourceControl(stackRCID, portainer.StackResourceControl, 2))
	})
	require.NoError(t, err)

	admin := &security.RestrictedRequestContext{UserID: 1, IsAdmin: true, User: &portainer.User{ID: 1, Role: portainer.AdministratorRole}}
	owner := &security.RestrictedRequestContext{UserID: 2, User: &portainer.User{ID: 2, Role: portainer.StandardUserRole}}
	other := &security.RestrictedRequestContext{UserID: 3, User: &portainer.User{ID: 3, Role: portainer.StandardUserRole}}

	f := func(description string, ctx *security.RestrictedRequestContext, containerID string, labels map[string]string, wantAllowed bool) {
		t.Helper()

		var allowed bool
		err := store.ViewTx(func(tx dataservices.DataStoreTx) error {
			var err error
			allowed, err = containerAccessAllowed(tx, endpointID, ctx, containerID, labels)

			return err
		})

		require.NoError(t, err)
		require.Equal(t, wantAllowed, allowed, description)
	}

	f("admin bypasses the check", admin, "admin-only", nil, true)
	f("standard user denied on administrators-only container", other, "admin-only", nil, false)
	f("owner is allowed", owner, "owned", nil, true)
	f("non-owner denied on private container", other, "owned", nil, false)
	f("public container allowed for any standard user", other, "public", nil, true)
	f("stack owner inherits access via compose label", owner, "unregistered-container", map[string]string{consts.ComposeStackNameLabel: stackName}, true)
	f("non-stack-owner denied via compose label inheritance", other, "unregistered-container", map[string]string{consts.ComposeStackNameLabel: stackName}, false)
	f("standard user denied when no resource control exists", other, "no-rc-container", nil, false)
	f("standard user denied for the portainer management container", other, "portainer", nil, false)
}
