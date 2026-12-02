package fileutils

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePathAcceptsNormalizedForms(t *testing.T) {
	ctx := context.Background()
	valid := []string{
		"/tmp/dir/",
		"./rel/file",
		"a//b",
		"/tmp/./x",
		"/tmp/dir/../sibling", // 含 .. 的路径仍然拒绝，见下
	}
	for _, p := range valid[:4] {
		require.NoError(t, ValidatePath(ctx, p), "path %q should be valid", p)
	}
	require.Error(t, ValidatePath(ctx, valid[4]))
	require.Error(t, ValidatePath(ctx, "../escape"))
	require.Error(t, ValidatePath(ctx, "a/../../b"))
}

func TestValidateAndGetFileInfoCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := ValidatePath(ctx, "/tmp/x")
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled))

	path := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	_, err = GetFileInfo(ctx, path)
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled))
}

func TestCopyFileCreatesDeepParentAndPreservesMode(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("content"), 0o644))
	require.NoError(t, os.Chmod(src, 0o644))

	dst := filepath.Join(dir, "a", "b", "c", "dst.txt")
	require.NoError(t, CopyFile(context.Background(), src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))

	info, err := os.Stat(dst)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}

	// 已存在的目标也应被源权限替换，而不是保留旧权限。
	existing := filepath.Join(dir, "existing.txt")
	require.NoError(t, os.WriteFile(existing, []byte("old"), 0o600))
	require.NoError(t, CopyFile(context.Background(), src, existing))
	info, err = os.Stat(existing)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}
}

func TestCopyFileReplacesSymlinkInsteadOfFollowing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside"), 0o644))
	src := filepath.Join(dir, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("secret"), 0o644))
	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink(outside, link))

	require.NoError(t, CopyFile(context.Background(), src, link))

	outsideData, err := os.ReadFile(outside)
	require.NoError(t, err)
	assert.Equal(t, "outside", string(outsideData), "must not write through destination symlink")

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.Zero(t, info.Mode()&os.ModeSymlink, "destination should be replaced by a regular file")

	linkData, err := os.ReadFile(link)
	require.NoError(t, err)
	assert.Equal(t, "secret", string(linkData))
}

func TestCopyDirRejectsSymlinkOverDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.MkdirAll(dst, 0o755))
	require.NoError(t, os.Symlink("target", filepath.Join(src, "node")))
	require.NoError(t, os.MkdirAll(filepath.Join(dst, "node"), 0o755))
	keep := filepath.Join(dst, "node", "keep.txt")
	require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o644))

	err := CopyDir(context.Background(), src, dst, true)
	require.Error(t, err)
	data, readErr := os.ReadFile(keep)
	require.NoError(t, readErr)
	assert.Equal(t, "keep", string(data), "existing directory content must not be deleted")
}

func TestCopyDirRejectsDestinationInsideSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "f"), []byte("x"), 0o644))

	err := CopyDir(context.Background(), src, filepath.Join(src, "sub"), true)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrDestinationInsideSource))
	_, statErr := os.Stat(filepath.Join(src, "sub"))
	assert.True(t, os.IsNotExist(statErr), "destination must not be created")
}

func TestMoveRejectsDestinationInsideSource(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "f"), []byte("x"), 0o644))

	err := Move(context.Background(), src, filepath.Join(src, "sub"))
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrDestinationInsideSource))
	_, statErr := os.Stat(filepath.Join(src, "f"))
	require.NoError(t, statErr)
}

func TestMoveSameFileIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o644))
	require.NoError(t, Move(context.Background(), path, path))
	_, err := os.Stat(path)
	require.NoError(t, err)
}

func TestMoveOverwritesExistingFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0o644))
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0o644))

	require.NoError(t, Move(context.Background(), src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "new", string(data))
	_, err = os.Stat(src)
	assert.True(t, os.IsNotExist(err))
}

func TestMoveCrossDeviceKeepsPreExistingTemp(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /dev/shm to exercise a different filesystem")
	}
	shm, err := os.MkdirTemp("/dev/shm", "fileutils-move-")
	if err != nil {
		t.Skipf("/dev/shm unavailable: %v", err)
	}
	defer func() { _ = os.RemoveAll(shm) }()

	src := filepath.Join(t.TempDir(), "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("data"), 0o644))
	dst := filepath.Join(shm, "dst.txt")
	pre := dst + ".tmp"
	require.NoError(t, os.MkdirAll(pre, 0o755))
	important := filepath.Join(pre, "important.txt")
	require.NoError(t, os.WriteFile(important, []byte("important"), 0o644))

	require.NoError(t, Move(context.Background(), src, dst))
	_, statErr := os.Stat(important)
	require.NoError(t, statErr, "Move must not delete a pre-existing dst.tmp")
	got, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "data", string(got))
}

func TestRemoveDanglingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), link))
	require.NoError(t, Remove(context.Background(), link))
	_, err := os.Lstat(link)
	assert.True(t, os.IsNotExist(err))

	link2 := filepath.Join(dir, "dangling2")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing2"), link2))
	require.NoError(t, RemoveAll(context.Background(), link2))
	_, err = os.Lstat(link2)
	assert.True(t, os.IsNotExist(err))
}

func TestRemoveAllHonorsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	require.NoError(t, os.MkdirAll(target, 0o755))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := RemoveAll(ctx, target)
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled))
	_, statErr := os.Stat(target)
	require.NoError(t, statErr, "canceled RemoveAll must not delete")
}

func TestSafeRemoveAllRejectsSymlinkBypass(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /etc as the protected target")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "etc")
	require.NoError(t, os.Symlink("/etc", link))

	err := SafeRemoveAll(context.Background(), filepath.Join(link, "passwd"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "系统路径子目录")
	_, statErr := os.Stat("/etc/passwd")
	require.NoError(t, statErr)
}

func TestSafeRemoveAllRejectsCurrentWorkingDirectoryParent(t *testing.T) {
	oldWD, err := os.Getwd()
	require.NoError(t, err)
	defer func() { _ = os.Chdir(oldWD) }()

	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	require.NoError(t, os.MkdirAll(child, 0o755))
	require.NoError(t, os.Chdir(child))

	err = SafeRemoveAll(context.Background(), dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "当前工作目录")
	_, statErr := os.Stat(dir)
	require.NoError(t, statErr)
}

func TestWriteReaderToFileCleansTempOnError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.txt")
	err := WriteReaderToFile(context.Background(), &errorReader{}, target, 0o644, false)
	require.Error(t, err)
	entries, readErr := os.ReadDir(dir)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "failed write must not leave temp files")
}

func TestWriteReaderToFileDefaultsZeroMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits are not meaningful on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "out.txt")
	require.NoError(t, WriteReaderToFile(context.Background(), strings.NewReader("x"), target, 0, false))
	info, err := os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
}

func TestWriteReaderToFileNoOverwriteKeepsContent(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.txt")
	require.NoError(t, os.WriteFile(target, []byte("original"), 0o644))

	err := WriteReaderToFile(context.Background(), strings.NewReader("new"), target, 0o644, false)
	require.Error(t, err)
	data, readErr := os.ReadFile(target)
	require.NoError(t, readErr)
	assert.Equal(t, "original", string(data))
}

func TestCopyDirRejectsSymlinkDestination(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0o644))

	realDst := filepath.Join(root, "real-dst")
	require.NoError(t, os.Mkdir(realDst, 0o755))
	linkDst := filepath.Join(root, "link-dst")
	if err := os.Symlink(realDst, linkDst); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	err := CopyDir(context.Background(), src, linkDst, true)
	require.Error(t, err)
	entries, readErr := os.ReadDir(realDst)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "symlink destination must not receive copied files")
}

func TestCopyDirReadOnlySource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits are not meaningful on Windows")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "sub", "f.txt"), []byte("data"), 0o644))
	require.NoError(t, os.Chmod(filepath.Join(src, "sub"), 0o555))
	require.NoError(t, os.Chmod(src, 0o555))
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(src, "sub"), 0o755)
		_ = os.Chmod(src, 0o755)
	})

	dst := filepath.Join(root, "dst")
	err := CopyDir(context.Background(), src, dst, true)
	if err != nil {
		// Restore modes so TempDir cleanup can remove the tree.
		_ = os.Chmod(filepath.Join(dst, "sub"), 0o755)
		_ = os.Chmod(dst, 0o755)
	}
	require.NoError(t, err)
	info, statErr := os.Stat(dst)
	require.NoError(t, statErr)
	assert.Equal(t, os.FileMode(0o555), info.Mode().Perm())
	data, readErr := os.ReadFile(filepath.Join(dst, "sub", "f.txt"))
	require.NoError(t, readErr)
	assert.Equal(t, "data", string(data))
	_ = os.Chmod(filepath.Join(dst, "sub"), 0o755)
	_ = os.Chmod(dst, 0o755)
}

func TestMoveSymlinkOntoItsTargetRejected(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real.txt")
	require.NoError(t, os.WriteFile(real, []byte("data"), 0o644))
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	err := Move(context.Background(), link, real)
	require.Error(t, err)
	info, statErr := os.Lstat(link)
	require.NoError(t, statErr)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "source symlink must remain")
	data, readErr := os.ReadFile(real)
	require.NoError(t, readErr)
	assert.Equal(t, "data", string(data))
}
