package resourcecontrols

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/http/security"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

const (
	adminUserID portainer.UserID = 1
	ownerUserID portainer.UserID = 2
	publicRCID                   = portainer.ResourceControlID(1)
	privateRCID                  = portainer.ResourceControlID(2)
)

func TestResourceControlUpdateTransitions(t *testing.T) {
	t.Parallel()

	_, ds := datastore.MustNewTestStore(t, true, false)

	err := ds.UpdateTx(func(tx dataservices.DataStoreTx) error {
		err := tx.ResourceControl().Create(&portainer.ResourceControl{
			ID: publicRCID, ResourceID: "public", Type: portainer.ContainerResourceControl, Public: true,
		})
		require.NoError(t, err)

		return tx.ResourceControl().Create(&portainer.ResourceControl{
			ID: privateRCID, ResourceID: "private", Type: portainer.ContainerResourceControl,
			UserAccesses: []portainer.UserResourceAccess{{UserID: ownerUserID, AccessLevel: portainer.ReadWriteAccessLevel}},
		})
	})
	require.NoError(t, err)

	handler := &Handler{DataStore: ds}

	update := func(id portainer.ResourceControlID, isAdmin bool, public bool) int {
		body := `{"Users": [` + strconv.Itoa(int(ownerUserID)) + `]}`
		if public {
			body = `{"Public": true}`
		}

		userID := ownerUserID
		if isAdmin {
			userID = adminUserID
		}

		r := httptest.NewRequest(http.MethodPut, "/resource_controls/"+strconv.Itoa(int(id)), strings.NewReader(body))
		r = mux.SetURLVars(r, map[string]string{"id": strconv.Itoa(int(id))})
		r = r.WithContext(security.StoreRestrictedRequestContext(r, &security.RestrictedRequestContext{
			IsAdmin: isAdmin,
			UserID:  userID,
		}))

		rr := httptest.NewRecorder()
		if err := handler.resourceControlUpdate(rr, r); err != nil {
			return err.StatusCode
		}

		return rr.Code
	}

	isPublic := func(id portainer.ResourceControlID) bool {
		rc, err := ds.ResourceControl().Read(id)
		require.NoError(t, err)

		return rc.Public
	}

	// A non-admin cannot make a public resource control non-public
	require.Equal(t, http.StatusForbidden, update(publicRCID, false, false))
	require.True(t, isPublic(publicRCID))

	// A non-admin can keep a public resource control public
	require.Equal(t, http.StatusOK, update(publicRCID, false, true))
	require.True(t, isPublic(publicRCID))

	// A non-admin can still update a non-public resource control they own
	require.Equal(t, http.StatusOK, update(privateRCID, false, false))
	require.False(t, isPublic(privateRCID))

	// A non-admin can make a non-public resource control public
	require.Equal(t, http.StatusOK, update(privateRCID, false, true))
	require.True(t, isPublic(privateRCID))

	// An admin can make a public resource control non-public
	require.Equal(t, http.StatusOK, update(publicRCID, true, false))
	require.False(t, isPublic(publicRCID))
}
