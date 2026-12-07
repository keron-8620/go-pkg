//go:build !windows

package serializer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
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
	_, err := ReadJSON(path, &got)
	require.ErrorIs(t, err, fs.ErrPermission)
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

// EINVAL 表示文件系统不支持目录 fsync，应视为成功；这与 fileutils 的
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

// rename 已提交后目录 fsync 失败属于“部分成功”：目标内容已更新，写入必须
// 返回实际写入的字节数而不是 0，同时保留错误。
func TestWriteFileAtomicSyncDirFailureReturnsWrittenBytes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 用户不受目录权限限制")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "atomic.bin")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
	// 0300：可写、可进入，但不能打开目录做 fsync；rename 本身仍会成功。
	require.NoError(t, os.Chmod(dir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	data := []byte("new-data")
	written, err := writeFileAtomic(context.Background(), path, data, DefaultOptions())
	require.Error(t, err)
	require.Contains(t, err.Error(), "sync directory after rename")
	require.EqualValues(t, len(data), written)

	require.NoError(t, os.Chmod(dir, 0o700))
	require.Equal(t, string(data), string(mustReadFile(t, path)))
	assertNoTempFiles(t, dir, "atomic.bin")
}
