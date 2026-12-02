//go:build windows

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsCrossDeviceWindowsErrno(t *testing.T) {
	require.True(t, isCrossDevice(syscall.Errno(17)), "ERROR_NOT_SAME_DEVICE must be treated as cross-device")
	require.True(t, isCrossDevice(&os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.Errno(17)}))
	require.False(t, isCrossDevice(os.ErrPermission))
}

func TestMoveOverwritesExistingFileWindows(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0o644))
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0o644))

	require.NoError(t, Move(context.Background(), src, dst))

	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	require.Equal(t, "new", string(data))
	_, err = os.Stat(src)
	require.True(t, os.IsNotExist(err))
}
