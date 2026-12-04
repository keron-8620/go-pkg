//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuickOperationsHaveNoContext(t *testing.T) {
	// 编译期断言：这些函数不再接收 context.Context。
	var (
		_ = []func(string) error{ValidatePath, EnsureParentDir, Remove, RemoveEmptyDir}
		_ = []func(string, os.FileMode) error{Mkdir, MkdirAll}
		_ = []func(string) (os.FileInfo, error){GetFileInfo}
	)
}
func TestCopyDirPreserveOwner(t *testing.T) {
	if os.Geteuid() != 0 && runtime.GOOS == "darwin" {
		t.Skip("darwin 上普通用户不能 chown 到其他用户，且本测试只验证自身属主")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	srcFile := filepath.Join(src, "f")
	writeFile(t, srcFile, "x", 0o644)
	uid := os.Geteuid()
	require.NoError(t, os.Chown(srcFile, uid, os.Getegid()))

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true, PreserveOwner: true}))
	info, err := os.Stat(filepath.Join(dst, "f"))
	require.NoError(t, err)
	st, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	assert.Equal(t, uint32(uid), st.Uid)
}

func TestCopyDirPreserveModeBits(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	srcFile := filepath.Join(src, "setuid-file")
	writeFile(t, srcFile, "x", 0o755)
	if err := os.Chmod(srcFile, 0o755|os.ModeSetuid); err != nil {
		t.Skipf("cannot set setuid bit: %v", err)
	}

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true, PreserveModeBits: true}))
	info, err := os.Stat(filepath.Join(dst, "setuid-file"))
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSetuid)
}

func TestCopyDirPreserveHardlinks(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	first := filepath.Join(src, "a")
	writeFile(t, first, "shared", 0o644)
	second := filepath.Join(src, "b")
	require.NoError(t, os.Link(first, second))

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true, PreserveHardlinks: true}))
	infoA, err := os.Stat(filepath.Join(dst, "a"))
	require.NoError(t, err)
	infoB, err := os.Stat(filepath.Join(dst, "b"))
	require.NoError(t, err)
	assert.True(t, os.SameFile(infoA, infoB), "hardlink relationship must be preserved")

	plain := filepath.Join(root, "plain")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, plain, true, CopyOptions{NoSync: true}))
	infoA, err = os.Stat(filepath.Join(plain, "a"))
	require.NoError(t, err)
	infoB, err = os.Stat(filepath.Join(plain, "b"))
	require.NoError(t, err)
	assert.False(t, os.SameFile(infoA, infoB), "hardlink preservation must be opt-in")
}

func TestCopyDirPreserveXattrs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr preservation is implemented on Linux only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	srcFile := filepath.Join(src, "f")
	writeFile(t, srcFile, "x", 0o644)
	if err := syscall.Setxattr(srcFile, "user.fileutils.test", []byte("value"), 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true, PreserveXattrs: true}))
	buf := make([]byte, 32)
	n, err := syscall.Getxattr(filepath.Join(dst, "f"), "user.fileutils.test", buf)
	require.NoError(t, err)
	assert.Equal(t, "value", string(buf[:n]))
}

func TestCopyFileSparseOption(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("sparse copying is implemented on Linux only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "sparse")
	f, err := os.Create(src)
	require.NoError(t, err)
	const size = 1 << 20
	require.NoError(t, f.Truncate(size))
	_, err = f.WriteAt([]byte("data"), size/2)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyFileWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, Sparse: true}))
	info, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, int64(size), info.Size())
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, []byte("data"), data[size/2:size/2+4])
	assert.Zero(t, data[0])
}

func TestSyncStatsDirs(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "a", "b"), 0o755))
	writeFile(t, filepath.Join(src, "a", "b", "f"), "x", 0o644)
	dst := filepath.Join(root, "dst")

	stats, err := SyncNewFilesWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Copied)
	assert.GreaterOrEqual(t, stats.Dirs, 3, "target root plus a and b")
}
