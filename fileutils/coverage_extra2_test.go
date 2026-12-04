package fileutils

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMoveErrorBranches 覆盖 Move 的入口校验、目标解析与父目录创建错误分支。
func TestMoveErrorBranches(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)
	dir := filepath.Join(root, "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	writeFile(t, filepath.Join(dir, "file"), "y", 0o644)

	// 源路径为空。
	require.Error(t, Move(ctx, "", filepath.Join(root, "dst")))
	// 目标路径包含不安全的父目录引用。
	require.Error(t, Move(ctx, file, ".."))
	// 源路径不存在。
	err := Move(ctx, filepath.Join(root, "missing"), filepath.Join(root, "dst"))
	require.ErrorContains(t, err, "stat source path")
	// 目标路径的父级是普通文件，Lstat 返回 ENOTDIR。
	err = Move(ctx, file, filepath.Join(file, "sub", "dst"))
	require.ErrorContains(t, err, "inspect destination path")
	// 目标目录拼接后与源相同：no-op。
	require.NoError(t, Move(ctx, filepath.Join(dir, "file"), dir))

	// 目标父目录是悬空符号链接，EnsureParentDir 失败。
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))
	err = Move(ctx, file, filepath.Join(dangling, "dst"))
	require.ErrorContains(t, err, "ensure destination parent directory")
}

// TestMkdirErrorBranches 覆盖 Mkdir/MkdirAll 的父目录缺失、ENOTDIR 与悬空链接分支。
func TestMkdirErrorBranches(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)

	// 父目录不存在：os.Mkdir 返回 ENOENT。
	require.ErrorContains(t, Mkdir(filepath.Join(root, "missing", "child"), 0o755), "create directory")
	// 最终路径位于普通文件之下：Lstat 返回 ENOTDIR。
	require.ErrorContains(t, MkdirAll(filepath.Join(file, "sub"), 0o755), "inspect path")

	// 父路径是悬空符号链接：Lstat 最终路径 ENOENT，os.MkdirAll 失败。
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))
	require.ErrorContains(t, MkdirAll(filepath.Join(dangling, "sub"), 0o755), "create directory tree")
}

// TestWriteReaderErrorBranches 覆盖 WriteReaderToFile 的状态检查与临时文件创建错误。
func TestWriteReaderErrorBranches(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)

	// 路径校验失败。
	require.ErrorContains(t, WriteReaderToFile(ctx, strings.NewReader("data"), "..", 0o644, true), "path validation failed")
	// 父级是普通文件：Lstat 返回 ENOTDIR。
	err := WriteReaderToFile(ctx, strings.NewReader("data"), filepath.Join(file, "sub", "out"), 0o644, true)
	require.ErrorContains(t, err, "inspect file status")
	// 父路径是悬空符号链接：MkdirAll 失败。
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))
	err = WriteReaderToFile(ctx, strings.NewReader("data"), filepath.Join(dangling, "out"), 0o644, true)
	require.ErrorContains(t, err, "create directory")

	// 目标目录只读：CreateTemp 失败。
	if os.Geteuid() != 0 {
		readOnly := filepath.Join(root, "readonly")
		require.NoError(t, os.Mkdir(readOnly, 0o555))
		t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
		err = WriteReaderToFile(ctx, strings.NewReader("data"), filepath.Join(readOnly, "out"), 0o644, true)
		require.ErrorContains(t, err, "create temporary file")
	}
}

// TestCopyFileEnsureParentFailure 覆盖 copyFile 的 EnsureParentDir 失败分支。
func TestCopyFileEnsureParentFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "data", 0o644)
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))

	err := CopyFile(ctx, src, filepath.Join(dangling, "dst"))
	require.ErrorContains(t, err, "ensure parent directory")
}

// TestCopySymlinkSameTargetNoop 覆盖 copySymlink 发现目标链接指向相同时的 no-op 分支。
func TestCopySymlinkSameTargetNoop(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFile(t, target, "data", 0o644)
	src := filepath.Join(root, "link-src")
	dst := filepath.Join(root, "link-dst")
	require.NoError(t, os.Symlink("target", src))
	require.NoError(t, os.Symlink("target", dst))

	require.NoError(t, copySymlink(ctx, src, dst, CopyOptions{}))
	got, err := os.Readlink(dst)
	require.NoError(t, err)
	require.Equal(t, "target", got)
}

// TestCopyDirDanglingParentFailure 覆盖 copyDir 创建目标目录失败的清理分支。
func TestCopyDirDanglingParentFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	writeFile(t, filepath.Join(src, "f.txt"), "data", 0o644)
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))

	err := CopyDir(ctx, src, filepath.Join(dangling, "dst"), true)
	require.ErrorContains(t, err, "create destination directory")
}

// TestExclusiveFallbackCopyError 覆盖 createExclusiveFromTemp 退化路径的复制错误。
func TestExclusiveFallbackCopyError(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	tempDir := filepath.Join(root, "temp-dir")
	require.NoError(t, os.Mkdir(tempDir, 0o755))
	dst := filepath.Join(root, "dst")

	// 部分文件系统/平台允许 read(2) 读取目录，此时该错误分支不适用。
	probe, openErr := os.Open(tempDir)
	require.NoError(t, openErr)
	_, readErr := io.ReadAll(probe)
	_ = probe.Close()
	if readErr == nil {
		t.Skip("filesystem allows reading directories; EISDIR branch not applicable")
	}

	// 临时路径是目录：硬链接失败后走退化路径，从目录复制数据报错。
	err := createExclusiveFromTemp(ctx, tempDir, dst)
	require.ErrorContains(t, err, "copy temporary file to destination")
	_, statErr := os.Lstat(dst)
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

// TestWritePrivateKeyFileReplaceFailure 覆盖私钥替换失败分支（目标是目录）。
func TestWritePrivateKeyFileReplaceFailure(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "key-dir")
	require.NoError(t, os.Mkdir(target, 0o700))

	err := WritePrivateKeyFile(target, []byte("key-data"))
	require.ErrorContains(t, err, "replace private key file")
}

// TestWritePrivateKeyFileCreateTempFailure 覆盖私钥目录只读导致临时文件创建失败。
func TestWritePrivateKeyFileCreateTempFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 用户绕过权限检查")
	}
	root := t.TempDir()
	readOnly := filepath.Join(root, "readonly")
	require.NoError(t, os.Mkdir(readOnly, 0o555))
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })

	err := WritePrivateKeyFile(filepath.Join(readOnly, "id_ed25519"), []byte("key-data"))
	require.ErrorContains(t, err, "create temporary private key file")
}

// TestGetFileInfoAndListFileInfoErrors 覆盖 Lstat 的 ENOTDIR 错误分支。
func TestGetFileInfoAndListFileInfoErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)
	path := filepath.Join(file, "sub")

	_, err := GetFileInfo(path)
	require.ErrorContains(t, err, "stat path")
	_, err = ListFileInfo(ctx, path)
	require.ErrorContains(t, err, "stat path")
}

// TestEnsureParentDirFailure 覆盖 EnsureParentDir 的 MkdirAll 失败分支。
func TestEnsureParentDirFailure(t *testing.T) {
	root := t.TempDir()
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))

	err := EnsureParentDir(filepath.Join(dangling, "out"))
	require.ErrorContains(t, err, "create parent directory")
}

// TestSyncDirMissing 覆盖 syncDir 打开目录失败的保护分支。
func TestSyncDirMissing(t *testing.T) {
	require.Error(t, syncDir(filepath.Join(t.TempDir(), "missing")))
}

// TestListFileInfoDepthLimitError 覆盖递归深度超过上限的错误分支。
func TestListFileInfoDepthLimitError(t *testing.T) {
	root := t.TempDir()
	path := root
	for i := 0; i < maxTreeDepth; i++ {
		path = filepath.Join(path, "d")
		require.NoError(t, os.Mkdir(path, 0o755))
	}
	_, err := ListFileInfo(context.Background(), root)
	require.ErrorContains(t, err, "directory depth limit exceeded")
}

// TestExclusiveExistingHardlinkError 覆盖硬链接发现目标已存在的错误分支。
func TestExclusiveExistingHardlinkError(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "temp")
	writeFile(t, temp, "data", 0o644)
	dst := filepath.Join(root, "dst")
	writeFile(t, dst, "old", 0o644)

	err := createExclusiveFromTemp(context.Background(), temp, dst)
	require.ErrorIs(t, err, os.ErrExist)
	require.ErrorIs(t, err, ErrPathExist)
}

// TestRemoveAndEmptyDirENOTDIR 覆盖 Lstat 非 ErrNotExist 的错误分支。
func TestRemoveAndEmptyDirENOTDIR(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)
	path := filepath.Join(file, "sub")

	require.ErrorContains(t, Remove(path), "inspect path status")
	require.ErrorContains(t, RemoveEmptyDir(path), "stat path")
}

// TestSyncNewFilesTargetENOTDIR 覆盖文件分支目标检查的 ENOTDIR 错误。
func TestSyncNewFilesTargetENOTDIR(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	writeFile(t, src, "data", 0o644)
	file := filepath.Join(root, "regular")
	writeFile(t, file, "x", 0o644)

	_, err := SyncNewFiles(ctx, src, filepath.Join(file, "sub"), true)
	require.ErrorContains(t, err, "inspect destination path")
}

// TestCopyDirDestinationENOTDIR 覆盖目标 Lstat 返回 ENOTDIR 的分支。
func TestCopyDirDestinationENOTDIR(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	file := filepath.Join(root, "regular")
	writeFile(t, file, "x", 0o644)

	err := CopyDir(ctx, src, filepath.Join(file, "sub"), true)
	require.ErrorContains(t, err, "inspect destination directory")
}

// TestRemoveAllErrors 覆盖 RemoveAll 的取消与 Lstat ENOTDIR 分支。
func TestRemoveAllErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)

	require.ErrorIs(t, RemoveAll(canceledContext(t), root), context.Canceled)
	require.ErrorContains(t, RemoveAll(ctx, filepath.Join(file, "sub")), "inspect path status")
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root 用户绕过权限检查")
	}
}

// TestUnreadableDirectoryBranches 覆盖各 API 读取无权限目录的错误分支。
func TestUnreadableDirectoryBranches(t *testing.T) {
	skipIfRoot(t)
	ctx := context.Background()
	root := t.TempDir()

	newUnreadableDir := func(name string) string {
		dir := filepath.Join(root, name)
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o644))
		require.NoError(t, os.Chmod(dir, 0o000))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		return dir
	}

	t.Run("CopyDir", func(t *testing.T) {
		src := newUnreadableDir("copy-src")
		err := CopyDir(ctx, src, filepath.Join(root, "copy-dst"), true)
		require.ErrorContains(t, err, "read source directory entries")
	})
	t.Run("SyncNewFiles", func(t *testing.T) {
		src := newUnreadableDir("sync-src")
		_, err := SyncNewFiles(ctx, src, filepath.Join(root, "sync-dst"), true)
		require.ErrorContains(t, err, "read source directory entries")
	})
	t.Run("ListFileInfo", func(t *testing.T) {
		dir := newUnreadableDir("list-src")
		_, err := ListFileInfo(ctx, dir)
		require.ErrorContains(t, err, "read directory entries")
	})
	t.Run("RemoveAll", func(t *testing.T) {
		dir := newUnreadableDir("remove-src")
		err := RemoveAll(ctx, dir)
		require.ErrorContains(t, err, "read directory entries")
	})
}

// TestWritePrivateKeyFileSyncDirFailure 覆盖私钥写入后同步目录失败的清理分支。
func TestWritePrivateKeyFileSyncDirFailure(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	dir := filepath.Join(root, "keys")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.Chmod(dir, 0o300))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := WritePrivateKeyFile(filepath.Join(dir, "id_ed25519"), []byte("key-data"))
	require.ErrorContains(t, err, "fsync private key directory")
}

// TestWritePrivateKeyFileMkdirAllFailure 覆盖父目录不可创建的分支。
func TestWritePrivateKeyFileMkdirAllFailure(t *testing.T) {
	root := t.TempDir()
	dangling := filepath.Join(root, "dangling")
	require.NoError(t, os.Symlink(filepath.Join(root, "missing-dir"), dangling))

	err := WritePrivateKeyFile(filepath.Join(dangling, "sub", "id_ed25519"), []byte("key-data"))
	require.ErrorContains(t, err, "create private key directory")
}
