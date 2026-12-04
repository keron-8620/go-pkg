//go:build unix

package fileutils

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinkFileErrorsAndSuccess(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	writeFile(t, existing, "x", 0o644)
	dst := filepath.Join(root, "dst")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, linkFile(canceled, existing, dst), context.Canceled)

	assert.Error(t, linkFile(context.Background(), filepath.Join(root, "missing"), dst))

	require.NoError(t, linkFile(context.Background(), existing, dst))
	a, err := os.Stat(existing)
	require.NoError(t, err)
	b, err := os.Stat(dst)
	require.NoError(t, err)
	assert.True(t, os.SameFile(a, b))
}

func TestSparseAllHole(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("sparse copying is Linux-only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "hole")
	f, err := os.Create(src)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(1<<20))
	require.NoError(t, f.Close())

	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyFileWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, Sparse: true}))
	info, err := os.Stat(dst)
	require.NoError(t, err)
	assert.Equal(t, int64(1<<20), info.Size())
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Zero(t, data[0])
}

func TestSparseNonSparseFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("sparse copying is Linux-only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "plain")
	require.NoError(t, os.WriteFile(src, []byte("plain content"), 0o644))
	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyFileWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, Sparse: true}))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "plain content", string(data))
}

func TestCopyFileXattrsMissingSource(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr code is Linux-only")
	}
	root := t.TempDir()
	err := copyFileXattrs(filepath.Join(root, "missing"), filepath.Join(root, "dst"))
	assert.Error(t, err)
	assert.False(t, errors.Is(err, syscall.ENOTSUP))
}

func TestGetXattrMissingAttribute(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr code is Linux-only")
	}
	f := filepath.Join(t.TempDir(), "f")
	writeFile(t, f, "x", 0o644)
	_, err := getXattr(f, "user.fileutils.missing")
	assert.True(t, errors.Is(err, syscall.ENODATA))
}

func TestMetadataNilInfo(t *testing.T) {
	assert.Nil(t, statInfo(nil))
	_, ok := fileKeyOf(nil)
	assert.False(t, ok)
	assert.Equal(t, uint64(1), linkCount(nil))
}

func TestSymlinkMetadataPreserveOwner(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFile(t, target, "x", 0o644)
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))
	dst := filepath.Join(root, "dst")

	require.NoError(t, copySymlink(context.Background(), link, dst, CopyOptions{PreserveOwner: true}))
	info, err := os.Lstat(dst)
	require.NoError(t, err)
	st, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	assert.Equal(t, uint32(os.Geteuid()), st.Uid)
}

func TestMoveCrossDeviceSymlinkPreserveOwner(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	src := filepath.Join(srcRoot, "link")
	require.NoError(t, os.Symlink("/etc/hostname", src))
	dst := filepath.Join(dstRoot, "link")
	require.NoError(t, MoveWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, PreserveOwner: true}))
	target, err := os.Readlink(dst)
	require.NoError(t, err)
	assert.Equal(t, "/etc/hostname", target)
	_, statErr := os.Lstat(src)
	assert.True(t, os.IsNotExist(statErr))
}

func TestCopyFileSparseCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	err := CopyFileWithOptions(ctx, src, filepath.Join(root, "dst"), CopyOptions{Sparse: true})
	assert.ErrorIs(t, err, context.Canceled)
}
