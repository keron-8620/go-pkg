//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadPrivateKeyRejectsWrongTypes(t *testing.T) {
	root := t.TempDir()
	// 目录。
	dir := filepath.Join(root, "dir")
	require.NoError(t, os.Mkdir(dir, 0o700))
	_, err := ReadPrivateKeyFile(dir)
	assert.ErrorIs(t, err, ErrNotRegular)

	// 符号链接。
	real := filepath.Join(root, "real")
	writeFile(t, real, "k", 0o600)
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(real, link))
	_, err = ReadPrivateKeyFile(link)
	assert.ErrorIs(t, err, ErrSymlink)
}

func TestReadPrivateKeyOpenError(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	path := filepath.Join(root, "key")
	writeFile(t, path, "k", 0o600)
	require.NoError(t, os.Chmod(path, 0o600))
	// 先通过 Lstat/权限检查，再让 O_NOFOLLOW 打开失败：换成 FIFO。
	// 这里更直接：把文件权限设为 0，Lstat 仍可见，open 失败。
	require.NoError(t, os.Chmod(path, 0o000))
	_, err := ReadPrivateKeyFile(path)
	assert.Error(t, err)
}

func TestWritePrivateKeyDirectoryIsSymlink(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "realdir")
	require.NoError(t, os.Mkdir(realDir, 0o700))
	linkDir := filepath.Join(root, "linkdir")
	require.NoError(t, os.Symlink(realDir, linkDir))
	err := WritePrivateKeyFile(filepath.Join(linkDir, "key"), []byte("k"))
	assert.ErrorContains(t, err, "directory")
}

func TestWriteReaderToFileCreateTempError(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	dstDir := filepath.Join(root, "ro")
	require.NoError(t, os.Mkdir(dstDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dstDir, 0o755) })
	err := WriteReaderToFile(context.Background(), &errorReader{}, filepath.Join(dstDir, "f"), 0o644, true)
	assert.Error(t, err)
}

func TestSyncNewFilesTypeConflicts(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "file-vs-dir"), 0o755))
	writeFile(t, filepath.Join(src, "file-vs-dir", "f"), "x", 0o644)
	writeFile(t, filepath.Join(src, "dir-vs-file"), "x", 0o644)

	dst := filepath.Join(root, "dst")
	require.NoError(t, os.Mkdir(dst, 0o755))
	writeFile(t, filepath.Join(dst, "file-vs-dir"), "conflict", 0o644)
	require.NoError(t, os.MkdirAll(filepath.Join(dst, "dir-vs-file"), 0o755))

	stats, err := SyncNewFilesWithOptions(context.Background(), src, dst, true, CopyOptions{NoSync: true})
	require.NoError(t, err)
	assert.Equal(t, 2, len(stats.Conflicts))
	assert.Equal(t, 2, stats.Skipped)
	assert.Equal(t, 0, stats.Copied)
}

func TestMoveDirectoryOverFileRenameError(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "srcdir")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	writeFile(t, filepath.Join(src, "sub", "f"), "x", 0o644)
	dst := filepath.Join(root, "dstfile")
	writeFile(t, dst, "x", 0o644)
	err := Move(context.Background(), src, dst)
	assert.Error(t, err)
	// 源目录应保持原样。
	_, statErr := os.Stat(filepath.Join(src, "sub", "f"))
	assert.NoError(t, statErr)
}

func TestMkdirAllThroughFile(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	writeFile(t, f, "x", 0o644)
	assert.Error(t, MkdirAll(filepath.Join(f, "a", "b"), 0o755))
}

func TestCopyDirWithOwnerAndXattrs(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	writeFile(t, filepath.Join(src, "f"), "x", 0o644)
	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyDirWithOptions(context.Background(), src, dst, true, CopyOptions{
		NoSync:         true,
		PreserveOwner:  true,
		PreserveXattrs: true,
	}))
	_, err := os.Stat(filepath.Join(dst, "f"))
	assert.NoError(t, err)
}
