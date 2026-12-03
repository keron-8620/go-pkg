//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMkdirAllRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))

	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink("target", link))
	assert.ErrorIs(t, MkdirAll(context.Background(), link, 0o755), ErrPathExist)

	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink("missing", dangling))
	assert.ErrorIs(t, MkdirAll(context.Background(), dangling, 0o755), ErrPathExist)
}

func TestEnsureParentDirFollowsSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(realDir, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink("real", link))

	require.NoError(t, EnsureParentDir(context.Background(), filepath.Join(link, "file.txt")))
	assert.NoFileExists(t, filepath.Join(realDir, "file.txt"))
}

func TestCopyFileSameSymlinkPathIsNoop(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	writeFile(t, target, "content", 0o640)
	link := filepath.Join(root, "link.txt")
	require.NoError(t, os.Symlink("target.txt", link))

	require.NoError(t, CopyFile(context.Background(), link, link))

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "自复制不应把符号链接替换成普通文件")

	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))
}

func TestCopyDirSamePathIsNoop(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "file.txt"), "content", 0o644)

	for _, copyContents := range []bool{true, false} {
		require.NoError(t, CopyDir(context.Background(), root, root, copyContents))
	}

	_, err := os.Lstat(filepath.Join(root, filepath.Base(root)))
	assert.True(t, os.IsNotExist(err), "同路径复制不应创建嵌套目录")
}

func TestCopyFileNoOverwriteJoinsErrorSentinels(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	dst := filepath.Join(root, "dst.txt")
	writeFile(t, src, "new", 0o644)
	writeFile(t, dst, "old", 0o644)

	err := copyFile(context.Background(), src, dst, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrExist)
	assert.ErrorIs(t, err, ErrPathExist)
	assert.Contains(t, err.Error(), dst)
	assert.NotContains(t, err.Error(), "\n", "错误消息应为单行")

	data, readErr := os.ReadFile(dst)
	require.NoError(t, readErr)
	assert.Equal(t, "old", string(data))
}

func TestWriteReaderToFileTargetIsDirectory(t *testing.T) {
	dir := t.TempDir()

	err := WriteReaderToFile(context.Background(), strings.NewReader("x"), dir, 0o600, true)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPathExist)
	assert.Contains(t, err.Error(), "目录")

	err = WriteReaderToFile(context.Background(), strings.NewReader("x"), dir, 0o600, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPathExist)
	assert.NotErrorIs(t, err, os.ErrExist)
	assert.Contains(t, err.Error(), "目标路径是目录")
	assert.NotContains(t, err.Error(), "\n")
}

func TestExclusiveFallbackRestoresModeAndMtime(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	tempPath := filepath.Join(srcRoot, "temp")
	writeFile(t, tempPath, "payload", 0o666)
	require.NoError(t, os.Chmod(tempPath, 0o640))
	mtime := time.Unix(1_600_000_000, 0)
	require.NoError(t, os.Chtimes(tempPath, mtime, mtime))

	old := syscall.Umask(0o077)
	defer syscall.Umask(old)

	dst := filepath.Join(dstRoot, "dst")
	require.NoError(t, createExclusiveFromTemp(context.Background(), tempPath, dst))

	info, err := os.Lstat(dst)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "退化路径应恢复临时文件权限")
	assert.Equal(t, mtime.Unix(), info.ModTime().Unix(), "退化路径应恢复临时文件 mtime")
}

func TestEnsurePrivateKeyDirBranches(t *testing.T) {
	root := t.TempDir()

	created, err := ensurePrivateKeyDir(root)
	require.NoError(t, err)
	assert.False(t, created)

	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o600)
	_, err = ensurePrivateKeyDir(file)
	assert.ErrorContains(t, err, "不是目录")

	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(root, link))
	_, err = ensurePrivateKeyDir(link)
	assert.ErrorContains(t, err, "符号链接")

	direct := filepath.Join(root, "direct")
	created, err = ensurePrivateKeyDir(direct)
	require.NoError(t, err)
	assert.True(t, created, "Mkdir 成功的目录应标记为本次创建")

	nested := filepath.Join(root, "a", "b")
	created, err = ensurePrivateKeyDir(nested)
	require.NoError(t, err)
	assert.False(t, created, "MkdirAll 无法确认创建者，不应标记为本次创建")
	info, statErr := os.Stat(nested)
	require.NoError(t, statErr)
	assert.True(t, info.IsDir())
}

func TestWritePrivateKeyFileReplacesExisting(t *testing.T) {
	root := t.TempDir()
	key := filepath.Join(root, "key.pem")
	writeFile(t, key, "old", 0o600)

	require.NoError(t, WritePrivateKeyFile(key, []byte("new-secret")))

	data, err := os.ReadFile(key)
	require.NoError(t, err)
	assert.Equal(t, "new-secret", string(data))
	info, err := os.Stat(key)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestMoveCrossDeviceCopyFailureKeepsSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位限制")
	}
	srcRoot, dstRoot := crossDeviceDirs(t)
	srcDir := filepath.Join(srcRoot, "src")
	require.NoError(t, os.Mkdir(srcDir, 0o755))
	srcFile := filepath.Join(srcDir, "file.txt")
	writeFile(t, srcFile, "content", 0o644)
	require.NoError(t, os.Chmod(srcFile, 0o000))
	t.Cleanup(func() { _ = os.Chmod(srcFile, 0o644) })

	err := Move(context.Background(), srcDir, filepath.Join(dstRoot, "dst"))
	require.Error(t, err)
	_, statErr := os.Stat(srcFile)
	assert.NoError(t, statErr, "复制失败时源文件必须保留")
	_, dstErr := os.Lstat(filepath.Join(dstRoot, "dst"))
	assert.True(t, os.IsNotExist(dstErr), "复制失败时不应留下目标")
}

func TestRemoveAllRemovesFIFO(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	require.NoError(t, RemoveAll(context.Background(), root))
	_, err := os.Lstat(fifo)
	assert.True(t, os.IsNotExist(err))
}

func TestCopyFileFollowsSourceSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	writeFile(t, target, "content", 0o640)
	link := filepath.Join(root, "link.txt")
	require.NoError(t, os.Symlink("target.txt", link))

	dst := filepath.Join(root, "dst.txt")
	require.NoError(t, CopyFile(context.Background(), link, dst))

	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))
	info, err := os.Lstat(dst)
	require.NoError(t, err)
	assert.Zero(t, info.Mode()&os.ModeSymlink, "复制源符号链接应写入普通文件")
}

func TestCopySymlinkReplacesDifferentTarget(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.Symlink("one", src))
	require.NoError(t, os.Symlink("two", dst))

	require.NoError(t, copySymlink(context.Background(), src, dst))
	linkTarget, err := os.Readlink(dst)
	require.NoError(t, err)
	assert.Equal(t, "one", linkTarget)
}

func TestRemoveEmptyDirErrorBranches(t *testing.T) {
	root := t.TempDir()
	assert.NoError(t, RemoveEmptyDir(context.Background(), root))

	file := filepath.Join(t.TempDir(), "file")
	writeFile(t, file, "x", 0o600)
	assert.ErrorContains(t, RemoveEmptyDir(context.Background(), file), "不是目录")

	nonEmpty := t.TempDir()
	writeFile(t, filepath.Join(nonEmpty, "child"), "x", 0o600)
	assert.Error(t, RemoveEmptyDir(context.Background(), nonEmpty))
}
