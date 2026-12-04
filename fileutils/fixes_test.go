package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMoveRejectsSymlinkToTargetFile 覆盖 P0 回归：直接目标路径。
func TestMoveRejectsSymlinkToTargetFile(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "f.txt")
	require.NoError(t, os.WriteFile(target, []byte("precious"), 0o644))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))

	err := Move(context.Background(), link, target)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source symlink points at the destination")
	assertRegularFileContent(t, target, "precious")
	assertSymlinkPointsTo(t, link, target)
}

// TestMoveRejectsSymlinkToTargetViaSymlinkedParent 覆盖 P0 回归：目标父目录
// 是符号链接时，os.Rename 会跟随父目录，旧实现只比较原始 dst 字符串而漏检，
// 会把目标文件替换成指向自身的符号链接（数据丢失）。
func TestMoveRejectsSymlinkToTargetViaSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	require.NoError(t, os.MkdirAll(targetDir, 0o755))
	target := filepath.Join(targetDir, "f.txt")
	require.NoError(t, os.WriteFile(target, []byte("precious"), 0o644))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))
	alias := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink(targetDir, alias))

	err := Move(context.Background(), link, filepath.Join(alias, "f.txt"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source symlink points at the destination")
	assertRegularFileContent(t, target, "precious")
	assertSymlinkPointsTo(t, link, target)
}

// TestMoveCrossDeviceRejectsSymlinkToTargetViaSymlinkedParent 覆盖跨设备分支
// 的同一缺陷。
func TestMoveCrossDeviceRejectsSymlinkToTargetViaSymlinkedParent(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	targetDir := filepath.Join(dstRoot, "target")
	require.NoError(t, os.MkdirAll(targetDir, 0o755))
	target := filepath.Join(targetDir, "f.txt")
	require.NoError(t, os.WriteFile(target, []byte("precious"), 0o644))
	link := filepath.Join(srcRoot, "link")
	require.NoError(t, os.Symlink(target, link))
	alias := filepath.Join(dstRoot, "alias")
	require.NoError(t, os.Symlink(targetDir, alias))

	err := Move(context.Background(), link, filepath.Join(alias, "f.txt"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "source symlink points at the destination")
	assertRegularFileContent(t, target, "precious")
	assertSymlinkPointsTo(t, link, target)
}

func TestCopyWithOptionsNoSync(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	srcFile := filepath.Join(root, "src.txt")
	require.NoError(t, os.WriteFile(srcFile, []byte("file"), 0o640))
	dstFile := filepath.Join(root, "dst.txt")
	require.NoError(t, CopyFileWithOptions(ctx, srcFile, dstFile, CopyOptions{NoSync: true}))
	assertRegularFileContent(t, dstFile, "file")

	srcDir := filepath.Join(root, "src-dir")
	require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "sub"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, "sub", "f.txt"), []byte("dir"), 0o600))
	dstDir := filepath.Join(root, "dst-dir")
	require.NoError(t, CopyDirWithOptions(ctx, srcDir, dstDir, true, CopyOptions{NoSync: true}))
	assertRegularFileContent(t, filepath.Join(dstDir, "sub", "f.txt"), "dir")

	syncSrc := filepath.Join(root, "sync-src")
	syncDst := filepath.Join(root, "sync-dst")
	require.NoError(t, os.MkdirAll(syncSrc, 0o755))
	require.NoError(t, os.MkdirAll(syncDst, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(syncSrc, "new.txt"), []byte("new"), 0o644))
	_, err := SyncNewFilesWithOptions(ctx, syncSrc, syncDst, true, CopyOptions{NoSync: true})
	require.NoError(t, err)
	assertRegularFileContent(t, filepath.Join(syncDst, "new.txt"), "new")
}

// TestSyncNewFilesDoesNotReplaceExistingFileWithSymlink 验证同步时目标已存在
// 普通文件则跳过符号链接，不会因为并发窗口删除用户文件。
func TestSyncNewFilesDoesNotReplaceExistingFileWithSymlink(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.MkdirAll(dst, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "target.txt"), []byte("t"), 0o644))
	require.NoError(t, os.Symlink("target.txt", filepath.Join(src, "link")))
	require.NoError(t, os.WriteFile(filepath.Join(dst, "link"), []byte("keep"), 0o644))

	_, err := SyncNewFiles(context.Background(), src, dst, true)
	require.NoError(t, err)
	assertRegularFileContent(t, filepath.Join(dst, "link"), "keep")
}

func TestWriteReaderToFilePreservesExistingMode(t *testing.T) {
	tests := []struct {
		name      string
		existing  os.FileMode
		requested os.FileMode
		want      os.FileMode
	}{
		{name: "不因默认值放宽", existing: 0o600, requested: 0o644, want: 0o600},
		{name: "允许显式收紧", existing: 0o644, requested: 0o600, want: 0o600},
		{name: "mode 为 0 时保留原权限", existing: 0o600, requested: 0, want: 0o600},
		{name: "mode 为 0 时保留 0640", existing: 0o640, requested: 0, want: 0o640},
		{name: "取权限交集", existing: 0o640, requested: 0o604, want: 0o600},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "secret.txt")
			require.NoError(t, os.WriteFile(path, []byte("old"), 0o600))
			// WriteFile 的 mode 受 umask 影响，显式 Chmod 让前置条件确定。
			require.NoError(t, os.Chmod(path, tc.existing))

			require.NoError(t, WriteReaderToFile(context.Background(), strings.NewReader("new"), path, tc.requested, true))

			info, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, tc.want, info.Mode().Perm())
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "new", string(data))
		})
	}
}

func TestWriteReaderToFileCreatesParents0755(t *testing.T) {
	// 0755 会被限制性 umask 掩盖；此时跳过，避免把测试环境差异当成失败。
	old := syscall.Umask(0)
	syscall.Umask(old)
	if old&0o055 != 0 {
		t.Skipf("umask %04o 会掩盖 0755 的 group/other 权限", old)
	}

	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "c.txt")
	require.NoError(t, WriteReaderToFile(context.Background(), strings.NewReader("x"), path, 0, true))

	info, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
}

func TestSyncNewFilesSkipsSameDirectory(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "f.txt"), []byte("x"), 0o644))
	_, err := SyncNewFiles(context.Background(), root, root, true)
	require.NoError(t, err)
}

func TestSyncNewFilesSkipsDirectoryOverFile(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// 嵌套条目：源目录 sub，目标同名条目是普通文件。
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "sub", "inside.txt"), []byte("x"), 0o644))
	require.NoError(t, os.MkdirAll(dst, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dst, "sub"), []byte("keep"), 0o644))

	_, err := SyncNewFiles(ctx, src, dst, true)
	require.NoError(t, err)
	assertRegularFileContent(t, filepath.Join(dst, "sub"), "keep")

	// 顶层：源目录，目标路径本身就是普通文件。
	src2 := filepath.Join(root, "src2")
	require.NoError(t, os.MkdirAll(src2, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src2, "f.txt"), []byte("x"), 0o644))
	dst2 := filepath.Join(root, "dst2")
	require.NoError(t, os.WriteFile(dst2, []byte("keep2"), 0o644))

	_, err = SyncNewFiles(ctx, src2, dst2, true)
	require.NoError(t, err)
	assertRegularFileContent(t, dst2, "keep2")
}

func TestResolvedRenameDestMissingParent(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "missing", "f.txt")
	assert.Equal(t, dst, resolvedRenameDest(dst))
}

// TestCopyDirCaseDistinctSiblings 验证大小写敏感文件系统上 A/a 两个同级文件
// 都会被复制；在大小写不敏感文件系统上自动跳过。
func TestCopyDirCaseDistinctSiblings(t *testing.T) {
	if runtime.GOOS == "darwin" && !caseSensitiveTmp(t) {
		t.Skip("case-insensitive filesystem")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "A"), []byte("upper"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "a"), []byte("lower"), 0o644))

	require.NoError(t, CopyDir(context.Background(), src, dst, true))
	assertRegularFileContent(t, filepath.Join(dst, "A"), "upper")
	assertRegularFileContent(t, filepath.Join(dst, "a"), "lower")
}

func caseSensitiveTmp(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "A"), []byte("a"), 0o644))
	_, err := os.Stat(filepath.Join(dir, "a"))
	return err != nil
}

func assertRegularFileContent(t *testing.T, path, want string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular(), "%s should be a regular file", path)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, string(data))
}

func assertSymlinkPointsTo(t *testing.T, link, want string) {
	t.Helper()
	info, err := os.Lstat(link)
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink, "%s should remain a symlink", link)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	assert.Equal(t, want, target)
}
