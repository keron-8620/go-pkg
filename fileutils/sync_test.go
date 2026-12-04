//go:build unix

package fileutils

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

// EINVAL 表示文件系统不支持目录 fsync，应视为成功；这与 serializer 的
// syncDirWith 契约一致，两个模块各自有测试锁定，避免漂移。
func TestSyncDirTreatsEINVALAsSuccess(t *testing.T) {
	require.NoError(t, syncDirWith(t.TempDir(), func(*os.File) error {
		return syscall.EINVAL
	}))
}

func TestSyncDirReturnsOtherErrors(t *testing.T) {
	err := syncDirWith(t.TempDir(), func(*os.File) error {
		return syscall.EIO
	})
	require.ErrorIs(t, err, syscall.EIO)
}

func TestSyncDirOpenError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	require.Error(t, syncDirWith(path, func(*os.File) error { return nil }))
}
