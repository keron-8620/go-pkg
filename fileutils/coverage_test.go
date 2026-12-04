//go:build unix

package fileutils

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), mode))
}

func canceledContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestCopyFileErrorBranches(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		err := copyFile(canceledContext(t), "src", "dst", true)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("invalid paths", func(t *testing.T) {
		assert.Error(t, copyFile(context.Background(), "", "dst", true))
		assert.Error(t, copyFile(context.Background(), "src", "", true))
		assert.Error(t, copyFile(context.Background(), "..", "dst", true))
		assert.Error(t, copyFile(context.Background(), "src", "..", true))
	})

	t.Run("missing source", func(t *testing.T) {
		err := copyFile(context.Background(), filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "dst"), true)
		assert.ErrorContains(t, err, "stat source file")
	})

	t.Run("source is a directory", func(t *testing.T) {
		root := t.TempDir()
		err := copyFile(context.Background(), root, filepath.Join(root, "dst"), true)
		assert.ErrorContains(t, err, "source path is a directory")
	})

	t.Run("source is not a regular file", func(t *testing.T) {
		root := t.TempDir()
		fifo := filepath.Join(root, "fifo")
		require.NoError(t, syscall.Mkfifo(fifo, 0o600))
		err := copyFile(context.Background(), fifo, filepath.Join(root, "dst"), true)
		assert.ErrorContains(t, err, "not a regular file")
	})

	t.Run("destination parent is a file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		err := copyFile(context.Background(), src, filepath.Join(src, "child"), true)
		assert.ErrorContains(t, err, "inspect destination path")
	})

	t.Run("same file is a no-op", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		assert.NoError(t, copyFile(context.Background(), src, src, true))
	})

	t.Run("hard link destination is a no-op", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		dst := filepath.Join(root, "dst.txt")
		writeFile(t, src, "x", 0o644)
		require.NoError(t, os.Link(src, dst))
		assert.NoError(t, copyFile(context.Background(), src, dst, true))
	})

	t.Run("copy into own parent directory is a no-op", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		assert.NoError(t, copyFile(context.Background(), src, root, true))
	})

	t.Run("destination directory contains a directory with the same name", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		dstDir := filepath.Join(root, "dst")
		require.NoError(t, os.MkdirAll(filepath.Join(dstDir, "src.txt"), 0o755))
		err := copyFile(context.Background(), src, dstDir, true)
		assert.ErrorContains(t, err, "destination path is a directory")
	})

	t.Run("no overwrite existing file in directory", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		dstDir := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(dstDir, 0o755))
		writeFile(t, filepath.Join(dstDir, "src.txt"), "old", 0o644)
		err := copyFile(context.Background(), src, dstDir, false)
		assert.ErrorIs(t, err, os.ErrExist)
	})

	t.Run("no overwrite existing file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		dst := filepath.Join(root, "dst.txt")
		writeFile(t, src, "new", 0o644)
		writeFile(t, dst, "old", 0o644)
		err := copyFile(context.Background(), src, dst, false)
		assert.ErrorIs(t, err, os.ErrExist)
	})

	t.Run("no overwrite creates a new file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		dst := filepath.Join(root, "dst.txt")
		writeFile(t, src, "content", 0o644)
		require.NoError(t, copyFile(context.Background(), src, dst, false))
		data, err := os.ReadFile(dst)
		require.NoError(t, err)
		assert.Equal(t, "content", string(data))
	})

	if os.Geteuid() != 0 {
		t.Run("source cannot be opened", func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src.txt")
			writeFile(t, src, "x", 0o000)
			t.Cleanup(func() { _ = os.Chmod(src, 0o644) })
			err := copyFile(context.Background(), src, filepath.Join(root, "dst.txt"), true)
			assert.ErrorContains(t, err, "open source file")
		})

		t.Run("destination directory is not writable", func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src.txt")
			writeFile(t, src, "x", 0o644)
			dstDir := filepath.Join(root, "ro")
			require.NoError(t, os.Mkdir(dstDir, 0o755))
			require.NoError(t, os.Chmod(dstDir, 0o555))
			t.Cleanup(func() { _ = os.Chmod(dstDir, 0o755) })
			err := copyFile(context.Background(), src, filepath.Join(dstDir, "dst.txt"), true)
			assert.ErrorContains(t, err, "create temporary destination file")
		})
	}
}

func TestCopySymlinkErrorBranches(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		assert.ErrorIs(t, copySymlink(canceledContext(t), "src", "dst", CopyOptions{}), context.Canceled)
	})

	t.Run("invalid paths", func(t *testing.T) {
		assert.Error(t, copySymlink(context.Background(), "", "dst", CopyOptions{}))
		assert.Error(t, copySymlink(context.Background(), "src", "..", CopyOptions{}))
	})

	t.Run("source is not a symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "file")
		writeFile(t, src, "x", 0o644)
		err := copySymlink(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{})
		assert.ErrorContains(t, err, "read symlink")
	})

	t.Run("identical destination symlink is a no-op", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src-link")
		dst := filepath.Join(root, "dst-link")
		require.NoError(t, os.Symlink("target", src))
		require.NoError(t, os.Symlink("target", dst))
		assert.NoError(t, copySymlink(context.Background(), src, dst, CopyOptions{}))
	})

	t.Run("destination is a directory", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src-link")
		require.NoError(t, os.Symlink("target", src))
		err := copySymlink(context.Background(), src, root, CopyOptions{})
		assert.ErrorContains(t, err, "destination path is a directory")
	})

	t.Run("destination parent is a file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src-link")
		dstFile := filepath.Join(root, "file")
		require.NoError(t, os.Symlink("target", src))
		writeFile(t, dstFile, "x", 0o644)
		err := copySymlink(context.Background(), src, filepath.Join(dstFile, "dst"), CopyOptions{})
		assert.ErrorContains(t, err, "inspect destination path")
	})

	t.Run("missing destination parent", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src-link")
		require.NoError(t, os.Symlink("target", src))
		err := copySymlink(context.Background(), src, filepath.Join(root, "missing", "dst"), CopyOptions{})
		assert.ErrorContains(t, err, "create symlink")
	})

	t.Run("creates a new symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src-link")
		dst := filepath.Join(root, "dst-link")
		require.NoError(t, os.Symlink("target", src))
		require.NoError(t, copySymlink(context.Background(), src, dst, CopyOptions{}))
		linkTarget, err := os.Readlink(dst)
		require.NoError(t, err)
		assert.Equal(t, "target", linkTarget)
	})

	if os.Geteuid() != 0 {
		t.Run("cannot remove existing destination", func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src-link")
			require.NoError(t, os.Symlink("target", src))
			ro := filepath.Join(root, "ro")
			require.NoError(t, os.Mkdir(ro, 0o755))
			dst := filepath.Join(ro, "dst")
			writeFile(t, dst, "old", 0o644)
			require.NoError(t, os.Chmod(ro, 0o555))
			t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })
			err := copySymlink(context.Background(), src, dst, CopyOptions{})
			assert.ErrorContains(t, err, "temporary symlink directory")
		})
	}
}

func TestCopyDirErrorBranches(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		assert.ErrorIs(t, copyDir(canceledContext(t), "src", "dst", true, 0), context.Canceled)
	})

	t.Run("depth limit", func(t *testing.T) {
		err := copyDir(context.Background(), "src", "dst", true, maxTreeDepth+1)
		assert.ErrorContains(t, err, "depth limit exceeded")
	})

	t.Run("invalid paths", func(t *testing.T) {
		assert.Error(t, copyDir(context.Background(), "", "dst", true, 0))
		assert.Error(t, copyDir(context.Background(), "src", "..", true, 0))
	})

	t.Run("missing source", func(t *testing.T) {
		err := copyDir(context.Background(), filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "dst"), true, 0)
		assert.ErrorContains(t, err, "stat source directory")
	})

	t.Run("source is a symlink", func(t *testing.T) {
		root := t.TempDir()
		target := filepath.Join(root, "target")
		require.NoError(t, os.Mkdir(target, 0o755))
		src := filepath.Join(root, "link")
		require.NoError(t, os.Symlink("target", src))
		err := copyDir(context.Background(), src, filepath.Join(root, "dst"), true, 0)
		assert.ErrorContains(t, err, "source directory must not be a symlink")
	})

	t.Run("source is a regular file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "file")
		writeFile(t, src, "x", 0o644)
		err := copyDir(context.Background(), src, filepath.Join(root, "dst"), true, 0)
		assert.ErrorContains(t, err, "source path is not a directory")
	})

	t.Run("destination is a symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		dst := filepath.Join(root, "dst-link")
		require.NoError(t, os.Symlink("target", dst))
		err := copyDir(context.Background(), src, dst, false, 0)
		assert.ErrorContains(t, err, "destination path must not be a symlink")
	})

	t.Run("same directory is a no-op", func(t *testing.T) {
		root := t.TempDir()
		assert.NoError(t, copyDir(context.Background(), root, root, false, 0))
	})

	t.Run("destination inside source", func(t *testing.T) {
		root := t.TempDir()
		err := copyDir(context.Background(), root, filepath.Join(root, "nested"), true, 0)
		assert.ErrorIs(t, err, ErrDestinationInsideSource)
	})

	t.Run("destination parent is a file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		file := filepath.Join(root, "file")
		writeFile(t, file, "x", 0o644)
		err := copyDir(context.Background(), src, filepath.Join(file, "dst"), false, 0)
		assert.ErrorContains(t, err, "inspect destination path")
	})

	t.Run("joined destination is a symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(dst, 0o755))
		require.NoError(t, os.Symlink("target", filepath.Join(dst, "src")))
		err := copyDir(context.Background(), src, dst, false, 0)
		assert.ErrorContains(t, err, "destination path must not be a symlink")
	})

	t.Run("entry type conflicts", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.MkdirAll(filepath.Join(src, "dir-entry"), 0o755))
		writeFile(t, filepath.Join(src, "file-entry"), "x", 0o644)
		require.NoError(t, os.MkdirAll(dst, 0o755))
		writeFile(t, filepath.Join(dst, "dir-entry"), "x", 0o644)
		require.NoError(t, os.Mkdir(filepath.Join(dst, "file-entry"), 0o755))

		err := copyDir(context.Background(), src, dst, true, 0)
		assert.ErrorIs(t, err, ErrPathExist)
	})

	t.Run("unsupported entry type", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(src, 0o755))
		require.NoError(t, syscall.Mkfifo(filepath.Join(src, "fifo"), 0o600))
		err := copyDir(context.Background(), src, dst, true, 0)
		assert.ErrorContains(t, err, "unsupported file type")
		_, statErr := os.Lstat(dst)
		assert.True(t, errors.Is(statErr, os.ErrNotExist), "created destination must be cleaned up")
	})

	if os.Geteuid() != 0 {
		t.Run("source directory cannot be read", func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			require.NoError(t, os.Mkdir(src, 0o755))
			require.NoError(t, os.Chmod(src, 0o000))
			t.Cleanup(func() { _ = os.Chmod(src, 0o755) })
			err := copyDir(context.Background(), src, filepath.Join(root, "dst"), true, 0)
			assert.ErrorContains(t, err, "read source directory entries")
		})
	}
}

func TestSyncNewFilesErrorBranches(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		_, err := syncNewFiles(canceledContext(t), "src", "dst", true, 0)
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("depth limit", func(t *testing.T) {
		_, err := syncNewFiles(context.Background(), "src", "dst", true, maxTreeDepth+1)
		assert.ErrorContains(t, err, "depth limit exceeded")
	})

	t.Run("invalid paths", func(t *testing.T) {
		_, err := syncNewFiles(context.Background(), "", "dst", true, 0)
		assert.Error(t, err)
		_, err = syncNewFiles(context.Background(), "src", "..", true, 0)
		assert.Error(t, err)
	})

	t.Run("missing source", func(t *testing.T) {
		_, err := syncNewFiles(context.Background(), filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "dst"), true, 0)
		assert.ErrorContains(t, err, "stat source path")
	})

	t.Run("source is a symlink", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Symlink("target", filepath.Join(root, "link")))
		_, err := syncNewFiles(context.Background(), filepath.Join(root, "link"), filepath.Join(root, "dst"), true, 0)
		assert.ErrorContains(t, err, "source path must not be a symlink")
	})

	t.Run("source is a fifo", func(t *testing.T) {
		root := t.TempDir()
		fifo := filepath.Join(root, "fifo")
		require.NoError(t, syscall.Mkfifo(fifo, 0o600))
		_, err := syncNewFiles(context.Background(), fifo, filepath.Join(root, "dst"), true, 0)
		assert.ErrorContains(t, err, "not a regular file")
	})

	t.Run("file destination parent is a file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		_, err := syncNewFiles(context.Background(), src, filepath.Join(src, "child"), true, 0)
		assert.ErrorContains(t, err, "inspect destination path")
	})

	t.Run("file destination directory already has the file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		dstDir := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(dstDir, 0o755))
		writeFile(t, filepath.Join(dstDir, "src.txt"), "old", 0o644)
		_, err := syncNewFiles(context.Background(), src, dstDir, true, 0)
		require.NoError(t, err)
		data, err := os.ReadFile(filepath.Join(dstDir, "src.txt"))
		require.NoError(t, err)
		assert.Equal(t, "old", string(data))
	})

	t.Run("file destination is itself", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src.txt")
		writeFile(t, src, "x", 0o644)
		_, err := syncNewFiles(context.Background(), src, src, true, 0)
		require.NoError(t, err)
	})

	t.Run("directory destination is a symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		dst := filepath.Join(root, "dst-link")
		require.NoError(t, os.Symlink("target", dst))
		_, err := syncNewFiles(context.Background(), src, dst, false, 0)
		require.NoError(t, err)
		info, err := os.Lstat(dst)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink, "目标symlink应保持不变")
		target, err := os.Readlink(dst)
		require.NoError(t, err)
		assert.Equal(t, "target", target)
	})

	t.Run("directory destination is itself", func(t *testing.T) {
		root := t.TempDir()
		_, err := syncNewFiles(context.Background(), root, root, false, 0)
		require.NoError(t, err)
	})

	t.Run("directory destination parent is a file", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		file := filepath.Join(root, "file")
		writeFile(t, file, "x", 0o644)
		_, err := syncNewFiles(context.Background(), src, filepath.Join(file, "dst"), false, 0)
		assert.ErrorContains(t, err, "inspect destination path")
	})

	t.Run("joined destination is a symlink", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		require.NoError(t, os.Mkdir(src, 0o755))
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(dst, 0o755))
		joined := filepath.Join(dst, "src")
		require.NoError(t, os.Symlink("target", joined))
		_, err := syncNewFiles(context.Background(), src, dst, false, 0)
		require.NoError(t, err)
		info, err := os.Lstat(joined)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink, "目标symlink应保持不变")
		target, err := os.Readlink(joined)
		require.NoError(t, err)
		assert.Equal(t, "target", target)
	})

	t.Run("existing entries are skipped", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.MkdirAll(src, 0o755))
		require.NoError(t, os.MkdirAll(dst, 0o755))
		writeFile(t, filepath.Join(src, "file"), "new", 0o644)
		writeFile(t, filepath.Join(dst, "file"), "old", 0o644)
		require.NoError(t, os.Symlink("target", filepath.Join(src, "link")))
		require.NoError(t, os.Symlink("other", filepath.Join(dst, "link")))
		_, err := syncNewFiles(context.Background(), src, dst, true, 0)
		require.NoError(t, err)
		data, err := os.ReadFile(filepath.Join(dst, "file"))
		require.NoError(t, err)
		assert.Equal(t, "old", string(data))
		linkTarget, err := os.Readlink(filepath.Join(dst, "link"))
		require.NoError(t, err)
		assert.Equal(t, "other", linkTarget)
	})

	t.Run("unsupported entry type", func(t *testing.T) {
		root := t.TempDir()
		src := filepath.Join(root, "src")
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(src, 0o755))
		require.NoError(t, syscall.Mkfifo(filepath.Join(src, "fifo"), 0o600))
		_, err := syncNewFiles(context.Background(), src, dst, true, 0)
		assert.ErrorContains(t, err, "unsupported file type")
		_, statErr := os.Lstat(dst)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))
	})

	if os.Geteuid() != 0 {
		t.Run("source directory cannot be read", func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			require.NoError(t, os.Mkdir(src, 0o755))
			require.NoError(t, os.Chmod(src, 0o000))
			t.Cleanup(func() { _ = os.Chmod(src, 0o755) })
			_, err := syncNewFiles(context.Background(), src, filepath.Join(root, "dst"), true, 0)
			assert.ErrorContains(t, err, "read source directory entries")
		})
	}
}

func TestExclusiveErrorBranches(t *testing.T) {
	t.Run("canceled context", func(t *testing.T) {
		assert.ErrorIs(t, createExclusiveFromTemp(canceledContext(t), "temp", "dst"), context.Canceled)
	})

	t.Run("missing temp file", func(t *testing.T) {
		err := createExclusiveFromTemp(context.Background(), filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "dst"))
		assert.ErrorContains(t, err, "stat temporary file")
	})

	t.Run("missing destination directory", func(t *testing.T) {
		root := t.TempDir()
		temp := filepath.Join(root, "temp")
		writeFile(t, temp, "x", 0o600)
		err := createExclusiveFromTemp(context.Background(), temp, filepath.Join(root, "missing", "dst"))
		assert.ErrorContains(t, err, "create destination file")
	})

	t.Run("existing destination on fallback path", func(t *testing.T) {
		shm, err := os.MkdirTemp("/dev/shm", "fileutils-exclusive-")
		if err != nil {
			t.Skipf("/dev/shm unavailable: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
		temp := filepath.Join(shm, "temp")
		writeFile(t, temp, "x", 0o600)
		dst := filepath.Join(t.TempDir(), "dst")
		writeFile(t, dst, "old", 0o644)

		err = createExclusiveFromTemp(context.Background(), temp, dst)
		assert.ErrorIs(t, err, os.ErrExist)
		data, readErr := os.ReadFile(dst)
		require.NoError(t, readErr)
		assert.Equal(t, "old", string(data))
	})
}

func TestSecureCoverage(t *testing.T) {
	t.Run("check owner", func(t *testing.T) {
		uid := uint32(os.Geteuid())
		assert.NoError(t, checkPrivateKeyOwner(statFileInfo{sys: &syscall.Stat_t{Uid: uid}}))
		assert.ErrorContains(t, checkPrivateKeyOwner(statFileInfo{sys: &syscall.Stat_t{Uid: uid + 1}}), "wrong owner")
		assert.NoError(t, checkPrivateKeyOwner(statFileInfo{}))
	})

	t.Run("read validation", func(t *testing.T) {
		root := t.TempDir()
		_, err := ReadPrivateKeyFile("")
		assert.ErrorContains(t, err, "cannot be empty")

		_, err = ReadPrivateKeyFile(filepath.Join(root, "missing"))
		assert.ErrorContains(t, err, "read private key file")

		link := filepath.Join(root, "link")
		require.NoError(t, os.Symlink("target", link))
		_, err = ReadPrivateKeyFile(link)
		assert.ErrorContains(t, err, "must not be a symlink")

		_, err = ReadPrivateKeyFile(root)
		assert.ErrorContains(t, err, "must be a regular file")

		wide := filepath.Join(root, "wide")
		writeFile(t, wide, "key", 0o644)
		// 限制性 umask 会把 0644 变成 0600，显式 Chmod 保证前置条件。
		require.NoError(t, os.Chmod(wide, 0o644))
		_, err = ReadPrivateKeyFile(wide)
		assert.ErrorContains(t, err, "permissions too permissive")

		empty := filepath.Join(root, "empty")
		writeFile(t, empty, "", 0o600)
		_, err = ReadPrivateKeyFile(empty)
		assert.ErrorContains(t, err, "private key file is empty")

		large := filepath.Join(root, "large")
		require.NoError(t, os.WriteFile(large, make([]byte, maxPrivateKeyBytes+1), 0o600))
		_, err = ReadPrivateKeyFile(large)
		assert.ErrorContains(t, err, "private key file too large")

		valid := filepath.Join(root, "valid")
		writeFile(t, valid, "secret", 0o600)
		data, err := ReadPrivateKeyFile(valid)
		require.NoError(t, err)
		assert.Equal(t, "secret", string(data))
	})

	t.Run("write validation and directory handling", func(t *testing.T) {
		root := t.TempDir()
		assert.ErrorContains(t, WritePrivateKeyFile("", []byte("k")), "path cannot be empty")
		assert.ErrorContains(t, WritePrivateKeyFile(filepath.Join(root, "key"), nil), "content cannot be empty")

		file := filepath.Join(root, "file")
		writeFile(t, file, "x", 0o644)
		assert.ErrorContains(t, WritePrivateKeyFile(filepath.Join(file, "key"), []byte("k")), "not a directory")

		symlinkDir := filepath.Join(root, "link-dir")
		require.NoError(t, os.Symlink(root, symlinkDir))
		assert.ErrorContains(t, WritePrivateKeyFile(filepath.Join(symlinkDir, "key"), []byte("k")), "must not be a symlink")

		assert.ErrorContains(t, WritePrivateKeyFile(filepath.Join(file, "sub", "key"), []byte("k")), "create private key directory")

		nested := filepath.Join(root, "a", "b", "key")
		require.NoError(t, WritePrivateKeyFile(nested, []byte("secret")))
		data, err := os.ReadFile(nested)
		require.NoError(t, err)
		assert.Equal(t, "secret", string(data))
		info, err := os.Stat(filepath.Dir(nested))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	})
}

type statFileInfo struct {
	mode os.FileMode
	size int64
	sys  any
}

func (f statFileInfo) Name() string       { return "fake-key" }
func (f statFileInfo) Size() int64        { return f.size }
func (f statFileInfo) Mode() os.FileMode  { return f.mode }
func (f statFileInfo) ModTime() time.Time { return time.Time{} }
func (f statFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f statFileInfo) Sys() any           { return f.sys }

func TestRemoveCoverage(t *testing.T) {
	t.Run("remove errors", func(t *testing.T) {
		assert.Error(t, Remove(""))
		assert.NoError(t, Remove(filepath.Join(t.TempDir(), "missing")))

		root := t.TempDir()
		writeFile(t, filepath.Join(root, "child"), "x", 0o644)
		err := Remove(root)
		assert.ErrorContains(t, err, "remove file or empty directory")

		file := filepath.Join(t.TempDir(), "file")
		writeFile(t, file, "x", 0o644)
		require.NoError(t, Remove(file))
	})

	t.Run("remove all errors", func(t *testing.T) {
		assert.ErrorIs(t, RemoveAll(canceledContext(t), "path"), context.Canceled)
		assert.Error(t, RemoveAll(context.Background(), ""))
		assert.ErrorContains(t, RemoveAll(context.Background(), "/"), "refusing to recursively remove the root directory")
		assert.NoError(t, RemoveAll(context.Background(), filepath.Join(t.TempDir(), "missing")))

		t.Chdir(t.TempDir())
		assert.ErrorContains(t, RemoveAll(context.Background(), "."), "refusing to recursively remove the current working directory")

		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink("/etc", link))
		require.NoError(t, RemoveAll(context.Background(), link))
		_, err := os.Lstat(link)
		assert.True(t, errors.Is(err, os.ErrNotExist))
	})

	t.Run("safe remove all errors", func(t *testing.T) {
		assert.ErrorIs(t, SafeRemoveAll(canceledContext(t), "path"), context.Canceled)
		assert.Error(t, SafeRemoveAll(context.Background(), ".."))
		assert.NoError(t, SafeRemoveAll(context.Background(), filepath.Join(t.TempDir(), "missing")))
		assert.ErrorContains(t, SafeRemoveAll(context.Background(), "/usr/test"), "safety check failed")

		root := t.TempDir()
		sub := filepath.Join(root, "sub")
		require.NoError(t, os.Mkdir(sub, 0o755))
		t.Chdir(sub)
		assert.ErrorContains(t, SafeRemoveAll(context.Background(), root), "parent of the current working directory")
	})

	t.Run("remove empty dir", func(t *testing.T) {
		assert.Error(t, RemoveEmptyDir(".."))
		assert.NoError(t, RemoveEmptyDir(filepath.Join(t.TempDir(), "missing")))

		root := t.TempDir()
		file := filepath.Join(root, "file")
		writeFile(t, file, "x", 0o644)
		assert.ErrorContains(t, RemoveEmptyDir(file), "path is not a directory")

		nonEmpty := filepath.Join(root, "non-empty")
		require.NoError(t, os.Mkdir(nonEmpty, 0o755))
		writeFile(t, filepath.Join(nonEmpty, "child"), "x", 0o644)
		assert.ErrorContains(t, RemoveEmptyDir(nonEmpty), "directory is not empty")

		link := filepath.Join(root, "link")
		require.NoError(t, os.Symlink(nonEmpty, link))
		assert.ErrorContains(t, RemoveEmptyDir(link), "path is not a directory")

		empty := filepath.Join(root, "empty")
		require.NoError(t, os.Mkdir(empty, 0o755))
		require.NoError(t, RemoveEmptyDir(empty))
		_, err := os.Lstat(empty)
		assert.True(t, errors.Is(err, os.ErrNotExist))
	})

	if os.Geteuid() != 0 {
		t.Run("remove all cannot read directory", func(t *testing.T) {
			root := t.TempDir()
			locked := filepath.Join(root, "locked")
			require.NoError(t, os.Mkdir(locked, 0o755))
			require.NoError(t, os.Chmod(locked, 0o000))
			t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
			err := RemoveAll(context.Background(), locked)
			assert.ErrorContains(t, err, "read directory entries")
		})
	}
}

func TestStatusCoverage(t *testing.T) {
	t.Run("list file info errors", func(t *testing.T) {
		assert.ErrorIs(t, func() error { _, err := ListFileInfo(canceledContext(t), "path"); return err }(), context.Canceled)
		_, err := ListFileInfo(context.Background(), "")
		assert.Error(t, err)
		_, err = ListFileInfo(context.Background(), filepath.Join(t.TempDir(), "missing"))
		assert.ErrorContains(t, err, "stat path")

		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0o644))
		require.NoError(t, os.Symlink("file", filepath.Join(root, "link")))
		_, err = listFileInfo(context.Background(), root, maxTreeDepth)
		assert.ErrorContains(t, err, "directory depth limit exceeded")
	})

	t.Run("symlinks are not followed", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "file"), "x", 0o644)
		require.NoError(t, os.Symlink("file", filepath.Join(root, "link")))
		node, err := ListFileInfo(context.Background(), filepath.Join(root, "link"))
		require.NoError(t, err)
		assert.True(t, node.IsSymlink)
		assert.False(t, node.IsDir)
		assert.Empty(t, node.Children)
	})

	if os.Geteuid() != 0 {
		t.Run("directory cannot be read", func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.Chmod(root, 0o000))
			t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
			_, err := ListFileInfo(context.Background(), root)
			assert.ErrorContains(t, err, "read directory entries")
		})
	}
}

func TestUtilsCoverage(t *testing.T) {
	t.Run("validate path", func(t *testing.T) {
		assert.Error(t, ValidatePath(""))
		assert.Error(t, ValidatePath("   "))
		assert.Error(t, ValidatePath("a\x00b"))
		assert.Error(t, ValidatePath(".."))
		assert.Error(t, ValidatePath("../x"))
		assert.Error(t, ValidatePath("a/../../b"))
		assert.NoError(t, ValidatePath("a/../b"))
		assert.NoError(t, ValidatePath("/tmp/a/../b"))
	})

	t.Run("get file info symlink", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "file"), "x", 0o644)
		require.NoError(t, os.Symlink("file", filepath.Join(root, "link")))
		info, err := GetFileInfo(filepath.Join(root, "link"))
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink)
		_, err = GetFileInfo(filepath.Join(root, "missing"))
		assert.ErrorContains(t, err, "path not found")
	})

	t.Run("ensure parent dir", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, EnsureParentDir(filepath.Join(root, "a", "b", "file")))
		info, err := os.Stat(filepath.Join(root, "a", "b"))
		require.NoError(t, err)
		assert.True(t, info.IsDir())
	})

	t.Run("is path within", func(t *testing.T) {
		assert.True(t, isPathWithin("/a", "/a/b"))
		assert.False(t, isPathWithin("/a", "/a"))
		assert.False(t, isPathWithin("/a/b", "/a"))
		assert.False(t, isPathWithin("/a", "/b"))
	})

	t.Run("context reader", func(t *testing.T) {
		r := ctxReader{ctx: canceledContext(t), r: io.LimitReader(nil, 0)}
		_, err := r.Read(make([]byte, 1))
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("same path", func(t *testing.T) {
		assert.True(t, samePath("/a/b", "/a/./b"))
		assert.False(t, samePath("/a", "/b"))
	})
}
