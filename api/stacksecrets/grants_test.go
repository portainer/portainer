package stacksecrets

import (
	"testing"

	spec "github.com/portainer/portainer/pkg/stacksecrets"
	"github.com/stretchr/testify/require"
)

func TestGrantPatterns(t *testing.T) {
	const prefix = "secret://production/apps/"
	a := Access{7, 42, "web-*", prefix + "*"}
	scope := Scope{7, 42, "web-prod"}
	key := prefix + "DB_PASSWORD"
	provider, err := GrantProvider(a.Source)
	require.NoError(t, err)
	require.Equal(t, "production", provider)
	require.True(t, a.allows(scope, key))
	for _, other := range []Scope{{9, 42, "web-prod"}, {7, 57, "web-prod"}, {7, 42, "web"}, {7, 42, "db-prod"}} {
		require.False(t, a.allows(other, key))
	}
	for _, other := range []string{
		"secret://local/apps/DB_PASSWORD", "secret://production/apps2/key",
		prefix + "db/key", key + "?version=1",
	} {
		require.False(t, a.allows(scope, other))
	}
	a.Service, a.Source = "*", prefix+"DB_*?version=1"
	require.True(t, a.allows(scope, key+"?version=1"))
	require.False(t, a.allows(scope, key+"?version=2"))
	require.False(t, a.allows(scope, prefix+"API_TOKEN?version=1"))
	require.True(t, a.CoversSecret(key))
	for _, invalid := range []string{"secret://*/apps/key", "secret://inf*/apps/key", prefix + "**", prefix + "[ab]", prefix + "*?version=*", prefix + "../*"} {
		_, err := GrantProvider(invalid)
		require.Error(t, err, invalid)
	}
	for _, invalid := range []string{"web-**", "web-?*", "web-[ab]*", "web/*"} {
		require.False(t, validService(invalid))
	}
	_, err = spec.ParsePlan(map[string]string{"KEY": prefix + "*"})
	require.Error(t, err)
}
