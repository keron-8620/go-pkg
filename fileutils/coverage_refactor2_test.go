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

func TestSecureReadPrivateKeyErrors(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "keydir")
	require.NoError(t, os.Mkdir(dir, 0o700))

	// 空文件。
	empty := filepath.Join(dir, "empty")
	writeFile(t, empty, "", 0o600)
	_, err := ReadPrivateKeyFile(empty)
	assert.ErrorContains(t, err, "empty")

	// 权限过宽。
	wide := filepath.Join(dir, "wide")
	writeFile(t, wide, "secret", 0o644)
	_, err = ReadPrivateKeyFile(wide)
	assert.ErrorContains(t, err, "permissions too permissive")

	// 超过大小上限。
	big := filepath.Join(dir, "big")
	f, err := os.Create(big)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(maxPrivateKeyBytes+1))
	require.NoError(t, f.Close())
	require.NoError(t, os.Chmod(big, 0o600))
	_, err = ReadPrivateKeyFile(big)
	assert.ErrorContains(t, err, "too large")

	// 路径不存在。
	_, err = ReadPrivateKeyFile(filepath.Join(root, "missing"))
	assert.Error(t, err)
}

func TestWritePrivateKeyFileErrors(t *testing.T) {
	root := t.TempDir()
	// 路径本身是已存在的目录，CreateTemp 之后 rename 失败。
	require.NoError(t, os.Mkdir(filepath.Join(root, "as-dir"), 0o700))
	err := WritePrivateKeyFile(filepath.Join(root, "as-dir"), []byte("k"))
	assert.Error(t, err)

	// 父路径是不可写的普通文件。
	plain := filepath.Join(root, "plain")
	writeFile(t, plain, "x", 0o644)
	err = WritePrivateKeyFile(filepath.Join(plain, "key"), []byte("k"))
	assert.Error(t, err)
}

func TestMkdirPathIsFile(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	writeFile(t, f, "x", 0o644)
	assert.ErrorIs(t, Mkdir(f, 0o755), ErrPathExist)
	assert.ErrorIs(t, MkdirAll(f, 0o755), ErrPathExist)
}

func TestGetFileInfoMissing(t *testing.T) {
	_, err := GetFileInfo(filepath.Join(t.TempDir(), "missing"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestListFileInfoMissingRoot(t *testing.T) {
	_, err := ListFileInfo(context.Background(), filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, err)
}

func TestEnsureParentDirParentIsFile(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	writeFile(t, f, "x", 0o644)
	err := EnsureParentDir(filepath.Join(f, "child"))
	assert.Error(t, err)
}

func TestCopyFileUnreadableSource(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o000)
	err := CopyFile(context.Background(), src, filepath.Join(root, "dst"))
	assert.Error(t, err)
}

func TestCopyFileUnwritableDestinationDir(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	dstDir := filepath.Join(root, "ro")
	require.NoError(t, os.Mkdir(dstDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dstDir, 0o755) })
	err := CopyFile(context.Background(), src, filepath.Join(dstDir, "dst"))
	assert.Error(t, err)
}

func TestCopyFileXattrsDestinationError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr code is Linux-only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	if err := syscall.Setxattr(src, "user.fileutils.test2", []byte("v"), 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}
	err := copyFileXattrs(src, filepath.Join(root, "missing-dir", "dst"))
	assert.Error(t, err)
}

func TestMkdirErrorContexts(t *testing.T) {
	root := t.TempDir()
	// 目标父路径是普通文件。
	f := filepath.Join(root, "f")
	writeFile(t, f, "x", 0o644)
	assert.Error(t, Mkdir(filepath.Join(f, "sub"), 0o755))
}

func TestMoveCrossDeviceDirectoryPreserveOptions(t *testing.T) {
	skipIfRoot(t)
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "tree")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	writeFile(t, filepath.Join(src, "sub", "f"), "x", 0o644)
	require.NoError(t, os.Chmod(filepath.Join(src, "sub", "f"), 0o755|os.ModeSetuid))

	dst := filepath.Join(dstRoot, "tree")
	require.NoError(t, MoveWithOptions(context.Background(), src, dst, CopyOptions{
		NoSync:           true,
		PreserveOwner:    true,
		PreserveModeBits: true,
	}))
	info, err := os.Stat(filepath.Join(dst, "sub", "f"))
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSetuid)
}

func TestMoveCrossDeviceSymlinkReplaceError(t *testing.T) {
	skipIfRoot(t)
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "link")
	require.NoError(t, os.Symlink("/etc/hostname", src))
	lockedDir := filepath.Join(dstRoot, "locked")
	require.NoError(t, os.Mkdir(lockedDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })
	err := MoveWithOptions(context.Background(), src, filepath.Join(lockedDir, "link"), CopyOptions{NoSync: true})
	assert.Error(t, err)
	// 源仍存在。
	_, statErr := os.Lstat(src)
	assert.NoError(t, statErr)
}

func TestSyncNewFilesRootIsSymlink(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	writeFile(t, filepath.Join(src, "f"), "x", 0o644)
	real := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(real, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(real, link))

	stats, err := SyncNewFilesWithOptions(context.Background(), src, link, false, CopyOptions{NoSync: true})
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Skipped)
}

func TestWriteReaderToFileOverwriteExclusiveFallback(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "f")
	err := WriteReaderToFile(context.Background(), &errorReader{}, path, 0o644, false)
	require.Error(t, err)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestResolvedPathEdgeCases(t *testing.T) {
	root := t.TempDir()
	// 父目录不存在时回退到最深已存在祖先。
	got := resolvedPath(filepath.Join(root, "a", "b", "c"))
	assert.Equal(t, filepath.Join(root, "a", "b", "c"), got)
	// 末端是符号链接时解析到目标。
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))
	resolved := resolvedPath(filepath.Join(link, "child"))
	assert.Equal(t, filepath.Join(target, "child"), resolved)
}
