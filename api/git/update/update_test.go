package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/stretchr/testify/require"
)

func TestUpdateGitObjectReplacesCheckoutOnlyAfterSuccessfulClone(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	project := filepath.Join(parent, "25")
	require.NoError(t, os.MkdirAll(filepath.Join(project, "deleted"), 0o750))
	require.NoError(t, os.Chmod(project, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(project, "deleted", "stale.env"), nil, 0o600))
	live := filepath.Join(project, "compose.yml")
	require.NoError(t, os.WriteFile(live, []byte("old"), 0o600))

	cfg := &gittypes.RepoConfig{ConfigHash: "old"}
	cloneErr := errors.New("interrupted clone")
	svc := testhelpers.NewGitServiceWithClone("new", func(dst string) error {
		require.NoError(t, os.Mkdir(filepath.Join(dst, ".git"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dst, "compose.yml"), []byte("partial"), 0o600))
		return cloneErr
	})

	updated, _, err := UpdateGitObject(t.Context(), svc, "stack:25", cfg, false, project)
	require.ErrorIs(t, err, cloneErr)
	require.False(t, updated)
	require.NoDirExists(t, filepath.Join(project, ".git"))
	content, err := os.ReadFile(live)
	require.NoError(t, err)
	require.Equal(t, "old", string(content))
	entries, err := os.ReadDir(parent)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	svc = testhelpers.NewGitServiceWithClone("new", func(dst string) error {
		require.NoDirExists(t, filepath.Join(dst, ".git"))
		return os.WriteFile(filepath.Join(dst, "compose.yml"), []byte("new"), 0o600)
	})
	updated, hash, err := UpdateGitObject(t.Context(), svc, "stack:25", cfg, false, project)
	require.NoError(t, err)
	require.True(t, updated)
	require.Equal(t, "new", hash)
	require.NoDirExists(t, filepath.Join(project, "deleted"))
	content, err = os.ReadFile(live)
	require.NoError(t, err)
	require.Equal(t, "new", string(content))
	info, err := os.Stat(project)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o750), info.Mode().Perm())
	entries, err = os.ReadDir(parent)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestUpdateGitObjectCreatesMissingProject(t *testing.T) {
	t.Parallel()

	project := filepath.Join(t.TempDir(), "compose", "25")
	svc := testhelpers.NewGitServiceWithClone("new", func(dst string) error {
		return os.WriteFile(filepath.Join(dst, "compose.yml"), []byte("services: {}"), 0o600)
	})
	_, _, err := UpdateGitObject(t.Context(), svc, "stack:25", &gittypes.RepoConfig{}, false, project)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(project, "compose.yml"))
}
