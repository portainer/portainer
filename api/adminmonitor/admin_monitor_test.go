package adminmonitor

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	portainer "github.com/portainer/portainer/api"
	i "github.com/portainer/portainer/api/internal/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_stopWithoutStarting(t *testing.T) {
	t.Parallel()
	monitor := New(1*time.Minute, nil)
	monitor.Stop()
}

func Test_stopCouldBeCalledMultipleTimes(t *testing.T) {
	t.Parallel()
	monitor := New(1*time.Minute, nil)
	monitor.Stop()
	monitor.Stop()
}

func Test_startOrStopCouldBeCalledMultipleTimesConcurrently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, test_startOrStopCouldBeCalledMultipleTimesConcurrently)
}

func test_startOrStopCouldBeCalledMultipleTimesConcurrently(t *testing.T) {
	monitor := New(1*time.Minute, nil)

	go monitor.Start(t.Context())
	monitor.Start(t.Context())

	go monitor.Stop()
	monitor.Stop()

	time.Sleep(2 * time.Second)
}

func Test_canStopStartedMonitor(t *testing.T) {
	t.Parallel()
	monitor := New(1*time.Minute, nil)
	monitor.Start(t.Context())
	assert.NotNil(t, monitor.cancellationFunc, "cancellation function is missing in started monitor")

	monitor.Stop()
	assert.Nil(t, monitor.cancellationFunc, "cancellation function should absent in stopped monitor")
}

func Test_start_shouldDisableInstanceAfterTimeout_ifNotInitialized(t *testing.T) {
	t.Parallel()
	timeout := 10 * time.Millisecond

	datastore := i.NewDatastore(i.WithUsers([]portainer.User{}))
	monitor := New(timeout, datastore)
	monitor.Start(t.Context())

	<-time.After(20 * timeout)
	assert.True(t, monitor.WasInstanceDisabled(), "monitor should have been timeout and instance is disabled")
}

func Test_WithRedirect(t *testing.T) {
	t.Parallel()

	f := func(disabled bool, target string, blocked bool) {
		t.Helper()

		monitor := New(time.Minute, nil)
		monitor.adminInitDisabled = disabled

		reached := false
		handler := monitor.WithRedirect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			reached = true
		}))

		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, target, nil))
		require.Equal(t, !blocked, reached, target)

		if !blocked {
			return
		}

		require.Equal(t, http.StatusSeeOther, rr.Code, target)
		require.Equal(t, RedirectReasonAdminInitTimeout, rr.Header().Get("redirect-reason"), target)
	}

	// origin-form API request
	f(true, "/api/users/admin/init", true)
	// absolute-form API request
	f(true, "http://portainer.example/api/users/admin/init", true)
	// encoded API prefix
	f(true, "/%61pi/users/admin/init", true)
	// encoded path separator
	f(true, "/api%2Fusers/admin/init", true)
	// restore
	f(true, "/api/restore", true)
	// status
	f(true, "/api/status", false)
	// status with query
	f(true, "/api/status?v=1", false)
	// public settings
	f(true, "/api/settings/public", false)
	// static asset
	f(true, "/index.html", false)
	// API requests pass through while the instance is enabled
	f(false, "/api/users/admin/init", false)
}
