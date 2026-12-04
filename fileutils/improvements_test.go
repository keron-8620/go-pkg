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

func TestErrorSentinels(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	dir := filepath.Join(root, "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	assert.ErrorIs(t, CopyFile(ctx, dir, filepath.Join(root, "file")), ErrIsDirectory)

	fifo := filepath.Join(root, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	assert.ErrorIs(t, CopyFile(ctx, fifo, filepath.Join(root, "fifo-out")), ErrNotRegular)

	src := filepath.Join(root, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	writeFile(t, filepath.Join(src, "sub", "f"), "x", 0o644)
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.MkdirAll(dst, 0o755))
	writeFile(t, filepath.Join(dst, "sub"), "conflict", 0o644)
	err := CopyDir(ctx, src, dst, true)
	assert.ErrorIs(t, err, ErrTypeConflict)
	assert.ErrorIs(t, err, ErrPathExist)

	inner := filepath.Join(src, "inner")
	assert.ErrorIs(t, CopyDir(ctx, src, inner, true), ErrDestinationInsideSource)

	linkSrc := filepath.Join(root, "link-src")
	require.NoError(t, os.Symlink(src, linkSrc))
	assert.ErrorIs(t, CopyDir(ctx, linkSrc, filepath.Join(root, "dst2"), true), ErrSymlink)

	nonEmpty := filepath.Join(root, "non-empty")
	require.NoError(t, os.Mkdir(nonEmpty, 0o755))
	writeFile(t, filepath.Join(nonEmpty, "x"), "1", 0o644)
	assert.ErrorIs(t, RemoveEmptyDir(nonEmpty), ErrDirectoryNotEmpty)
	assert.ErrorIs(t, RemoveEmptyDir(filepath.Join(nonEmpty, "x")), ErrIsDirectory)
}

func TestSyncNewFilesStats(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.MkdirAll(dst, 0o755))

	writeFile(t, filepath.Join(src, "new.txt"), "new", 0o644)
	writeFile(t, filepath.Join(dst, "new.txt"), "old", 0o644)
	writeFile(t, filepath.Join(src, "conflict"), "file", 0o644)
	require.NoError(t, os.Mkdir(filepath.Join(dst, "conflict"), 0o755))
	require.NoError(t, os.Symlink("target", filepath.Join(src, "link")))

	stats, err := SyncNewFiles(ctx, src, dst, true)
	require.NoError(t, err)
	assert.Equal(t, 1, stats.Copied)
	assert.Equal(t, 2, stats.Skipped)
	assert.Equal(t, []string{filepath.Join(dst, "conflict")}, stats.Conflicts)

	data, err := os.ReadFile(filepath.Join(dst, "new.txt"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(data))
}

func TestMoveWithOptionsNoSync(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	writeFile(t, src, "data", 0o644)
	dst := filepath.Join(root, "dst.txt")
	require.NoError(t, MoveWithOptions(ctx, src, dst, CopyOptions{NoSync: true}))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "data", string(data))
	_, err = os.Lstat(src)
	assert.True(t, os.IsNotExist(err))
}

func TestSafeRemoveAllWithOptions(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	protected := filepath.Join(root, "keep")
	require.NoError(t, os.MkdirAll(protected, 0o755))

	err := SafeRemoveAllWithOptions(ctx, filepath.Join(protected, "child"), SafeRemoveOptions{
		AdditionalProtected: []string{protected},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "protected path")

	if runtime.GOOS == "linux" {
		assert.Error(t, rejectUnsafeRemovePathForOpts("/home/user/tmp", "linux", SafeRemoveOptions{}))
		assert.NoError(t, rejectUnsafeRemovePathForOpts("/home/user/tmp", "linux", SafeRemoveOptions{AllowSystemSubdirs: true}))
	}
}

func TestWritePrivateKeyFileResolvesParentSymlink(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(realDir, 0o700))
	linkDir := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(realDir, linkDir))

	path := filepath.Join(linkDir, "sub", "key.pem")
	require.NoError(t, WritePrivateKeyFile(path, []byte("secret")))

	data, err := os.ReadFile(filepath.Join(realDir, "sub", "key.pem"))
	require.NoError(t, err)
	assert.Equal(t, "secret", string(data))
	info, err := os.Stat(filepath.Join(realDir, "sub", "key.pem"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestCopySymlinkReplacesExistingAtomically(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src-link")
	require.NoError(t, os.Symlink("target", src))
	dst := filepath.Join(root, "dst")
	writeFile(t, dst, "old", 0o644)

	require.NoError(t, copySymlink(ctx, src, dst, CopyOptions{}))
	target, err := os.Readlink(dst)
	require.NoError(t, err)
	assert.Equal(t, "target", target)
	_, err = os.Lstat(dst)
	require.NoError(t, err)
}

func TestCopyFileSamePathSkipsBeforeOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permission bits")
	}
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "unreadable.txt")
	writeFile(t, path, "secret", 0o644)
	require.NoError(t, os.Chmod(path, 0o000))
	defer func() { _ = os.Chmod(path, 0o644) }()

	// 源与目标相同：应在打开源之前完成 no-op 判定，不要求读权限。
	assert.NoError(t, CopyFile(ctx, path, path))
}

func TestSafeRemoveAllAdditionalProtectedSymlink(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.MkdirAll(filepath.Join(realDir, "child"), 0o755))
	linkDir := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink(realDir, linkDir))

	err := SafeRemoveAllWithOptions(ctx, filepath.Join(realDir, "child"), SafeRemoveOptions{
		AdditionalProtected: []string{linkDir},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProtectedPath)
	assert.Contains(t, err.Error(), "protected path")
	assert.DirExists(t, filepath.Join(realDir, "child"))
}

func TestSyncNewFilesSelfParentNoop(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "f.txt")
	writeFile(t, path, "x", 0o644)

	stats, err := SyncNewFiles(ctx, path, root, true)
	require.NoError(t, err)
	assert.Equal(t, 0, stats.Copied)
	assert.Equal(t, 0, stats.Skipped)
	assert.Equal(t, 0, len(stats.Conflicts))
}

func TestCopySymlinkExclusiveErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	regular := filepath.Join(root, "regular")
	writeFile(t, regular, "x", 0o644)
	err := copySymlinkExclusive(ctx, regular, filepath.Join(root, "out"), CopyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read symlink")

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	assert.ErrorIs(t, copySymlinkExclusive(canceled, regular, filepath.Join(root, "out2"), CopyOptions{}), context.Canceled)
}

func TestReplaceSymlinkErrors(t *testing.T) {
	root := t.TempDir()
	assert.Error(t, replaceSymlink("target", filepath.Join(root, "missing", "link")))

	dir := filepath.Join(root, "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	assert.Error(t, replaceSymlink("target", dir))
}

func TestSyncNewFilesRejectsUnsupportedType(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.Mkdir(src, 0o755))
	require.NoError(t, syscall.Mkfifo(filepath.Join(src, "fifo"), 0o600))

	_, err := SyncNewFiles(ctx, src, filepath.Join(root, "dst"), true)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegular)
}

func TestExclusiveFallbackCopiesUnreadableMode(t *testing.T) {
	if _, err := os.Stat("/dev/shm"); err != nil {
		t.Skip("/dev/shm unavailable")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read regardless of mode")
	}
	ctx := context.Background()
	root := t.TempDir()
	temp := filepath.Join(root, "temp")
	if err := os.WriteFile(temp, []byte("data"), 0o200); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join("/dev/shm", "fileutils-fallback-"+filepath.Base(root))
	defer os.Remove(dst)
	// 跨文件系统使 os.Link 失败，强制走 O_EXCL 回退路径。
	err := createExclusiveFromTempOpts(ctx, temp, dst, CopyOptions{NoSync: true})
	if err != nil {
		t.Fatalf("fallback failed: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o200 {
		t.Fatalf("perm not preserved: %v", info.Mode().Perm())
	}
	if err := os.Chmod(dst, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "data" {
		t.Fatalf("content mismatch: %q", data)
	}
}

func TestProtectedPathSentinel(t *testing.T) {
	err := rejectUnsafeRemovePathForOpts("/", "linux", SafeRemoveOptions{})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProtectedPath)

	root := t.TempDir()
	err = rejectUnsafeRemovePathForOpts(filepath.Join(root, "keep", "child"), "linux", SafeRemoveOptions{
		AdditionalProtected: []string{filepath.Join(root, "keep")},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProtectedPath)
}

func TestMovePartialFailureSentinel(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove from read-only parents")
	}
	srcRoot, dstRoot := crossDeviceDirs(t)
	srcDir := filepath.Join(srcRoot, "tree")
	require.NoError(t, os.Mkdir(srcDir, 0o755))
	writeFile(t, filepath.Join(srcDir, "f.txt"), "data", 0o644)
	require.NoError(t, os.Chmod(srcDir, 0o755))

	// 让删除源目录失败：源父目录不可写（目录本身可写，内容是本次复制的）。
	require.NoError(t, os.Chmod(srcRoot, 0o555))
	defer func() { _ = os.Chmod(srcRoot, 0o755) }()

	dst := filepath.Join(dstRoot, "moved")
	err := Move(context.Background(), srcDir, dst)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPartialMove)
	assert.DirExists(t, dst)
	assert.FileExists(t, filepath.Join(dst, "f.txt"))
	// 源目录仍在（其内容可能已被清空，但路径存在）。
	assert.DirExists(t, srcDir)
}

func TestSyncStatsDoNotDoubleStat(t *testing.T) {
	// 语义回归：跳过统计仍准确（recordSkip 复用调用方的 Lstat 结果）。
	stats := SyncStats{}
	dir := t.TempDir()
	srcInfo, err := os.Lstat(dir)
	require.NoError(t, err)
	recordSkip(&stats, dir, srcInfo, srcInfo)
	assert.Equal(t, 1, stats.Skipped)
	assert.Empty(t, stats.Conflicts)
}

// 删除受保护路径的祖先目录会连带删除受保护路径，必须一并拒绝。
func TestSafeRemoveAllRejectsAncestorOfProtectedPath(t *testing.T) {
	root := t.TempDir()
	protected := filepath.Join(root, "keep")
	require.NoError(t, os.MkdirAll(protected, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(protected, "data.txt"), []byte("keep"), 0o600))

	err := SafeRemoveAllWithOptions(context.Background(), root, SafeRemoveOptions{
		AdditionalProtected: []string{protected},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrProtectedPath)
	assert.FileExists(t, filepath.Join(protected, "data.txt"), "protected file must survive")
}
