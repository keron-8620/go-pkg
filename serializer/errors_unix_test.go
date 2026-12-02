//go:build !windows

package serializer

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadJSONPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 用户不受文件权限限制")
	}

	path := createFile(t, t.TempDir(), "denied.json", []byte(`{"key":"value"}`))
	require.NoError(t, os.Chmod(path, 0o000))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	var got map[string]string
	result, err := ReadJSON(path, &got)
	require.ErrorIs(t, err, fs.ErrPermission)
	require.NotNil(t, result)
	require.False(t, result.Success)
}

func TestWriteJSONPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 用户不受文件权限限制")
	}

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "readonly")
			require.NoError(t, os.Mkdir(dir, 0o500))
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

			path := filepath.Join(dir, "denied.json")

			_, err := WriteJSON(path, map[string]int{"a": 1}, WithAtomic(atomic))
			require.ErrorIs(t, err, fs.ErrPermission)
		})
	}
}

func TestSyncDir(t *testing.T) {
	require.NoError(t, syncDir(t.TempDir()))
}
