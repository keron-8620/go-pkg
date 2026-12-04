//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeFileInfo struct{}

func (fakeFileInfo) Name() string       { return "fake" }
func (fakeFileInfo) Size() int64        { return 0 }
func (fakeFileInfo) Mode() os.FileMode  { return 0o600 }
func (fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (fakeFileInfo) IsDir() bool        { return false }
func (fakeFileInfo) Sys() any           { return struct{}{} }

func TestMetadataWithNonStatInfo(t *testing.T) {
	info := fakeFileInfo{}
	assert.Nil(t, statInfo(info))
	_, ok := fileKeyOf(info)
	assert.False(t, ok)
	assert.Equal(t, uint64(1), linkCount(info))

	root := t.TempDir()
	assert.NoError(t, copyOwnership(filepath.Join(root, "unused"), info, true))
	assert.NoError(t, applySymlinkMetadata(filepath.Join(root, "unused"), info, CopyOptions{PreserveOwner: true}))
	assert.NoError(t, applyFileMetadata(filepath.Join(root, "unused"), info, CopyOptions{PreserveOwner: true}))
}

func TestApplyModeMetadataErrors(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	info, err := os.Stat(t.TempDir())
	require.NoError(t, err)
	assert.Error(t, applyModeBits(missing, info))
	assert.Error(t, applyFileMetadata(missing, info, CopyOptions{PreserveModeBits: true}))
}

func TestRemoveAllCanceledDirectly(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := removeAll(ctx, filepath.Join(root, "missing"))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestXattrEmptyValue(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr code is Linux-only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	if err := syscall.Setxattr(src, "user.fileutils.empty", nil, 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}
	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyFileWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, PreserveXattrs: true}))
	buf := make([]byte, 8)
	_, err := syscall.Getxattr(dst, "user.fileutils.empty", buf)
	require.NoError(t, err)
}

func TestXattrSetUnsupportedTarget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("xattr code is Linux-only")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	if err := syscall.Setxattr(src, "user.fileutils.dev", []byte("v"), 0); err != nil {
		t.Skipf("filesystem does not support user xattrs: %v", err)
	}
	// /dev/null 通常不允许设置 user xattr，应被视为“尽力而为”并跳过。
	_ = copyFileXattrs(src, "/dev/null")
}
