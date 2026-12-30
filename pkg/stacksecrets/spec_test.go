package stacksecrets

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestPlan(t *testing.T) {
	v := map[string]string{"TOKEN": "secret://prod/backend/API_KEY?version=3"}
	p, err := ParsePlan(v, nil, map[string]any{"retries": 0, "timeout": "3s"})
	require.NoError(t, err)
	require.Equal(t, Options{"startup", "3s", 0, "abort"}, p.Options)
	r, err := Parse(p.Bindings[0].Source)
	require.NoError(t, err)
	require.Equal(t, Reference{"prod", "/backend", "API_KEY", "3"}, r)
	for _, s := range []string{"secret://prod", "https://prod/token", "secret://prod/../key", "secret://prod/path//key", "secret://user@prod/key", "secret://prod/%2e./key", "secret://prod/key?url=bad", "secret://prod/key?version=2&version=3", "secret://prod/key#other"} {
		_, err := Parse(s)
		require.Error(t, err, s)
	}
	for _, o := range []map[string]any{{"timeout": "1h"}, {"resolve": "typo"}, {"retries": -2}, {"onFailure": "continue"}, {"extra": true}} {
		_, err := ParsePlan(v, o)
		require.Error(t, err)
	}
	for _, target := range []string{"/run/secrets/../a", "/etc/passwd", "/run/secrets/sub/file", "/run/secrets/."} {
		_, err := ParsePlan([]Binding{{v["TOKEN"], target, "file"}})
		require.Error(t, err)
	}
	_, err = ParsePlan([]Binding{{v["TOKEN"], "VAL", "environment"}, {v["TOKEN"], "VAL", "environment"}})
	require.Error(t, err)
}
