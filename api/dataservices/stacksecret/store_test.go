package stacksecret_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portainer/portainer/api/dataservices/stacksecret"
	"github.com/portainer/portainer/api/datastore"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
	"github.com/stretchr/testify/require"
)

func TestStoreLifecycle(t *testing.T) {
	_, db := datastore.MustNewTestStore(t, true, false)
	key := bytes.Repeat([]byte{7}, 32)
	_, err := stacksecret.New(db.Connection(), "local", key[:31])
	require.Error(t, err)
	store, err := stacksecret.New(db.Connection(), "local", key)
	require.NoError(t, err)
	const source = "secret://local/apps/password"
	ref, err := spec.Parse(source)
	require.NoError(t, err)
	first, second := "test-value-first-123", "test-value-second-456\n"
	for _, value := range []string{"", strings.Repeat("x", stacksecret.MaxValue+1)} {
		_, err = store.Write(source, 0, &value)
		require.ErrorIs(t, err, stacksecret.ErrInvalid)
	}
	_, err = store.Write(source+"?version=1", 0, &first)
	require.ErrorIs(t, err, stacksecret.ErrInvalid)
	_, err = store.Write(source, 0, &first)
	require.NoError(t, err)
	meta, err := store.Write(source, 1, &second)
	require.NoError(t, err)
	require.Equal(t, uint64(2), meta.Version)
	_, err = store.Write(source, 1, nil)
	require.ErrorIs(t, err, stacksecret.ErrConflict)
	_, err = stacksecret.New(db.Connection(), "local", make([]byte, 32))
	require.Error(t, err)
	other, err := stacksecret.New(db.Connection(), "local2", key)
	require.NoError(t, err)
	list, err := other.List()
	require.NoError(t, err)
	require.Empty(t, list)
	_, err = other.GetSecret(t.Context(), ref)
	require.ErrorIs(t, err, spec.ErrDenied)

	file := filepath.Join(t.TempDir(), "export.json")
	require.NoError(t, db.Export(file))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(data), source)
	require.NotContains(t, string(data), first)
	require.NotContains(t, string(data), strings.TrimSpace(second))
	_, restored := datastore.MustNewTestStore(t, true, false)
	require.NoError(t, restored.Import(file))
	store, err = stacksecret.New(restored.Connection(), "local", key)
	require.NoError(t, err)
	for version, want := range map[string]string{"": second, "latest": second, "1": first, "2": second} {
		ref.Version = version
		value, err := store.GetSecret(t.Context(), ref)
		require.NoError(t, err)
		require.Equal(t, want, string(value))
	}
	_, err = store.Write(source, 2, nil)
	require.NoError(t, err)
	list, err = store.List()
	require.NoError(t, err)
	require.Empty(t, list)
	meta, err = store.Write(source, 0, &first)
	require.NoError(t, err)
	require.Equal(t, uint64(3), meta.Version)
	for _, version := range []string{"1", "2", "4", "unknown"} {
		ref.Version = version
		_, err = store.GetSecret(t.Context(), ref)
		require.ErrorIs(t, err, spec.ErrMissing)
	}
	var record stacksecret.Record
	require.NoError(t, restored.Connection().GetObject(stacksecret.Bucket, []byte(source), &record))
	record.Ciphertexts[0][0] ^= 1
	require.NoError(t, restored.Connection().UpdateObject(stacksecret.Bucket, []byte(source), &record))
	ref.Version = ""
	value, err := store.GetSecret(t.Context(), ref)
	require.Error(t, err)
	require.Empty(t, value)
}
