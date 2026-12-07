package fileutils

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMove(t *testing.T) {
	ctx := context.Background()

	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	srcFile, err := os.CreateTemp(tempDir, "src")
	require.NoError(t, err)
	srcFilePath := srcFile.Name()
	_, err = srcFile.WriteString("test content")
	require.NoError(t, err)
	_ = srcFile.Close()

	dstFilePath := filepath.Join(tempDir, "dst.txt")
	err = Move(ctx, srcFilePath, dstFilePath)
	assert.NoError(t, err)

	srcExists, err := pathExists(srcFilePath)
	assert.NoError(t, err)
	assert.False(t, srcExists)

	dstExists, err := pathExists(dstFilePath)
	assert.NoError(t, err)
	assert.True(t, dstExists)

	subdirPath := filepath.Join(tempDir, "subdir")
	err = os.Mkdir(subdirPath, 0o755)
	require.NoError(t, err)

	err = Move(ctx, dstFilePath, subdirPath)
	assert.NoError(t, err)

	movedFilePath := filepath.Join(subdirPath, "dst.txt")
	movedExists, err := pathExists(movedFilePath)
	assert.NoError(t, err)
	assert.True(t, movedExists)
}

func TestMoveFromUnreadableSourceDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open directories regardless of mode")
	}
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "dst")
	require.NoError(t, os.Mkdir(srcDir, 0o700))
	require.NoError(t, os.Mkdir(dstDir, 0o700))
	src := filepath.Join(srcDir, "f.txt")
	dst := filepath.Join(dstDir, "f.txt")
	require.NoError(t, os.WriteFile(src, []byte("data"), 0o600))
	require.NoError(t, os.Chmod(srcDir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(srcDir, 0o700) })

	// rename 只需源目录写+执行权限；目录 fsync 需要读权限。源目录不可读时
	// 应跳过源侧同步，而不是在文件已经移动后返回 EACCES。
	require.NoError(t, Move(context.Background(), src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "data", string(data))
	_, err = os.Lstat(src)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestMoveDirectory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "sub", "f.txt"), []byte("data"), 0o644))

	dst := filepath.Join(root, "dst")
	require.NoError(t, Move(ctx, src, dst))

	data, err := os.ReadFile(filepath.Join(dst, "sub", "f.txt"))
	require.NoError(t, err)
	assert.Equal(t, "data", string(data))
	_, err = os.Lstat(src)
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

func TestMoveReplacesExistingFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	dst := filepath.Join(root, "dst.txt")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0o644))
	require.NoError(t, os.WriteFile(dst, []byte("old"), 0o644))

	require.NoError(t, Move(context.Background(), src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "new", string(data))
}

func TestMoveSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("target"), 0o644))
	src := filepath.Join(root, "link")
	require.NoError(t, os.Symlink("target.txt", src))

	dst := filepath.Join(root, "moved-link")
	require.NoError(t, Move(context.Background(), src, dst))

	linkTarget, err := os.Readlink(dst)
	require.NoError(t, err)
	assert.Equal(t, "target.txt", linkTarget)
	_, err = os.Lstat(src)
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

// 目标符号链接解析后与源指向同一文件时，Move 必须拒绝：跨文件系统降级
// 路径会把 copyFileOpts 的 no-op 当成复制成功并删除源，只留下悬空链接。
func TestMoveRejectsSymlinkDestinationAliasingSource(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("payload"), 0o644))
	dst := filepath.Join(root, "dst-link")
	require.NoError(t, os.Symlink(src, dst))

	err := Move(context.Background(), src, dst)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDestinationInsideSource)

	data, readErr := os.ReadFile(src)
	require.NoError(t, readErr, "源文件必须仍然存在")
	assert.Equal(t, "payload", string(data))
	linkTarget, linkErr := os.Readlink(dst)
	require.NoError(t, linkErr, "目标链接不应被替换")
	assert.Equal(t, src, linkTarget)
}

// 目标是目录时同样按最终组件判断：目录内的同名条目是源别名时也要拒绝。
func TestMoveRejectsSymlinkEntryInsideDestinationDir(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("payload"), 0o644))
	dir := filepath.Join(root, "destdir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	entry := filepath.Join(dir, filepath.Base(src))
	require.NoError(t, os.Symlink(src, entry))

	err := Move(context.Background(), src, dir)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDestinationInsideSource)

	_, statErr := os.Stat(src)
	require.NoError(t, statErr, "源文件必须仍然存在")
	linkTarget, linkErr := os.Readlink(entry)
	require.NoError(t, linkErr)
	assert.Equal(t, src, linkTarget)
}

// 跨文件系统场景是原始数据丢失路径：必须同样拒绝，且源文件不能被删除。
func TestMoveCrossDeviceRejectsSymlinkDestinationAliasingSource(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("cross-device"), 0o644))
	dst := filepath.Join(dstRoot, "dst-link")
	require.NoError(t, os.Symlink(src, dst))

	err := Move(context.Background(), src, dst)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDestinationInsideSource)

	data, readErr := os.ReadFile(src)
	require.NoError(t, readErr, "跨设备场景下源文件必须仍然存在")
	assert.Equal(t, "cross-device", string(data))
	linkTarget, linkErr := os.Readlink(dst)
	require.NoError(t, linkErr)
	assert.Equal(t, src, linkTarget)
}

// 指向其他文件的符号链接不是源别名，应保持原有覆盖语义（替换链接）。
func TestMoveReplacesSymlinkToDifferentFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("new"), 0o644))
	other := filepath.Join(root, "other.txt")
	require.NoError(t, os.WriteFile(other, []byte("other"), 0o644))
	dst := filepath.Join(root, "dst-link")
	require.NoError(t, os.Symlink(other, dst))

	require.NoError(t, Move(context.Background(), src, dst))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "new", string(data))
	_, statErr := os.Stat(other)
	require.NoError(t, statErr, "链接目标文件不应被修改")
	otherData, err := os.ReadFile(other)
	require.NoError(t, err)
	assert.Equal(t, "other", string(otherData))
}

func TestMoveRejectsNestedDestination(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))

	err := Move(context.Background(), src, filepath.Join(src, "nested"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDestinationInsideSource)
}

func TestMoveCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Move(ctx, "/tmp/a", "/tmp/b")
	assert.ErrorIs(t, err, context.Canceled)
}

// crossDeviceDirs 返回位于不同文件系统上的源/目标根目录；/dev/shm 不可用或
// 与当前临时目录同属一个文件系统时跳过。
func crossDeviceDirs(t *testing.T) (string, string) {
	t.Helper()
	shm, err := os.MkdirTemp("/dev/shm", "fileutils-move-")
	if err != nil {
		t.Skipf("/dev/shm unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shm) })
	dst := t.TempDir()
	if sameDevice(t, shm, dst) {
		t.Skipf("/dev/shm and %s are on the same filesystem", dst)
	}
	return shm, dst
}

// sameDevice 报告两个路径是否位于同一个文件系统。
func sameDevice(t *testing.T, a, b string) bool {
	t.Helper()
	aInfo, err := os.Stat(a)
	require.NoError(t, err)
	bInfo, err := os.Stat(b)
	require.NoError(t, err)
	aStat, aOK := aInfo.Sys().(*syscall.Stat_t)
	bStat, bOK := bInfo.Sys().(*syscall.Stat_t)
	if !aOK || !bOK {
		return false
	}
	return aStat.Dev == bStat.Dev
}

func TestMoveCrossDeviceFilePreservesMetadata(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("cross-device"), 0o640))
	// WriteFile 的 mode 受 umask 影响；显式 Chmod 保证源权限确定。
	require.NoError(t, os.Chmod(src, 0o640))
	mtime := time.Unix(1_600_000_000, 0)
	require.NoError(t, os.Chtimes(src, mtime, mtime))

	dst := filepath.Join(dstRoot, "dst.txt")
	require.NoError(t, Move(context.Background(), src, dst))

	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "cross-device", string(data))
	info, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	assert.Equal(t, mtime.Unix(), info.ModTime().Unix())
	_, err = os.Lstat(src)
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

func TestMoveCrossDeviceDirectory(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "srcdir")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(src, "sub", "f.txt"), []byte("dir-data"), 0o600))
	require.NoError(t, os.Symlink("sub/f.txt", filepath.Join(src, "link")))

	dst := filepath.Join(dstRoot, "dstdir")
	require.NoError(t, Move(context.Background(), src, dst))

	data, err := os.ReadFile(filepath.Join(dst, "sub", "f.txt"))
	require.NoError(t, err)
	assert.Equal(t, "dir-data", string(data))
	linkTarget, err := os.Readlink(filepath.Join(dst, "link"))
	require.NoError(t, err)
	assert.Equal(t, "sub/f.txt", linkTarget)
	_, err = os.Lstat(src)
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

func TestMoveCrossDeviceSymlink(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "link")
	require.NoError(t, os.Symlink("some/target", src))

	dst := filepath.Join(dstRoot, "link")
	require.NoError(t, Move(context.Background(), src, dst))

	linkTarget, err := os.Readlink(dst)
	require.NoError(t, err)
	assert.Equal(t, "some/target", linkTarget)
	_, err = os.Lstat(src)
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

func TestMoveCrossDeviceSourceRemovalFailureIsPartialSuccess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove files from a read-only directory")
	}
	srcRoot, dstRoot := crossDeviceDirs(t)
	locked := filepath.Join(srcRoot, "locked")
	require.NoError(t, os.Mkdir(locked, 0o755))
	src := filepath.Join(locked, "src.txt")
	require.NoError(t, os.WriteFile(src, []byte("partial"), 0o600))
	require.NoError(t, os.Chmod(locked, 0o555))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	dst := filepath.Join(dstRoot, "dst.txt")
	err := Move(context.Background(), src, dst)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destination written")
	dstData, readErr := os.ReadFile(dst)
	require.NoError(t, readErr)
	assert.Equal(t, "partial", string(dstData))
	_, statErr := os.Lstat(src)
	assert.NoError(t, statErr, "source should remain after a failed delete")
}

func TestMovePermissionErrorIsNotTreatedAsCrossDevice(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(srcDir, 0o755))
	src := filepath.Join(srcDir, "f.txt")
	require.NoError(t, os.WriteFile(src, []byte("x"), 0o600))
	require.NoError(t, os.Chmod(srcDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(srcDir, 0o755) })

	err := Move(context.Background(), src, filepath.Join(t.TempDir(), "dst.txt"))
	require.Error(t, err)
	assert.NotErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), "rename failed")
}
