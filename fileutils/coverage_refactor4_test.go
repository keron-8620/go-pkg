//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecordSkipBranches(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	require.NoError(t, os.Mkdir(dir, 0o755))
	file := filepath.Join(root, "f")
	writeFile(t, file, "x", 0o644)
	dirInfo, err := os.Lstat(dir)
	require.NoError(t, err)
	fileInfo, err := os.Lstat(file)
	require.NoError(t, err)

	stats := &SyncStats{}
	recordSkip(stats, file, dirInfo, nil) // nil existing 并使用真实 Lstat
	assert.Equal(t, 1, stats.Skipped)
	assert.Equal(t, []string{file}, stats.Conflicts)

	recordSkip(nil, file, dirInfo, fileInfo) // nil stats 直接返回

	stats2 := &SyncStats{}
	recordSkip(stats2, file, fileInfo, fileInfo) // 同类型不冲突
	assert.Zero(t, len(stats2.Conflicts))

	// existing 为 nil 且目标不存在：Lstat 失败后直接返回。
	stats3 := &SyncStats{}
	recordSkip(stats3, filepath.Join(root, "missing"), fileInfo, nil)
	assert.Equal(t, 1, stats3.Skipped)
	assert.Empty(t, stats3.Conflicts)
}

func TestMountPointHelpersLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("mountinfo helpers are Linux-only")
	}
	mountinfo := "1 0 0:1 / / rw - ext4 /dev/root rw\n" +
		"2 1 0:2 / /mnt/data\\040space rw - tmpfs tmpfs rw\n"
	mp, ok := mountPointWithinIn(mountinfo, "/mnt/data space")
	assert.True(t, ok)
	assert.Equal(t, "/mnt/data space", mp)
	_, ok = mountPointWithinIn(mountinfo, "/tmp")
	assert.False(t, ok)
	assert.True(t, pathAtOrBelow("/mnt/data space/sub", "/mnt/data space"))
	assert.Equal(t, "/mnt/data space", unescapeMountField("/mnt/data\\040space"))

	value, ok := parseOctalByte("040")
	assert.True(t, ok)
	assert.Equal(t, byte(0x20), value)
	_, ok = parseOctalByte("089")
	assert.False(t, ok)
	_, ok = parseOctalByte("777")
	assert.False(t, ok)
}

func TestCompactPathsByGOOS(t *testing.T) {
	paths := []string{"/Users/a", "/users/a", "/Users/b"}
	got := compactPaths(paths, "darwin")
	assert.Equal(t, []string{"/Users/a", "/Users/b"}, got)
	got = compactPaths(paths, "linux")
	assert.Equal(t, []string{"/Users/a", "/users/a", "/Users/b"}, got)
}

func TestExclusiveCrossDeviceFallback(t *testing.T) {
	srcRoot, dstRoot := crossDeviceDirs(t)
	temp := filepath.Join(srcRoot, "tempfile")
	writeFile(t, temp, "content", 0o644)
	dst := filepath.Join(dstRoot, "dst")
	require.NoError(t, createExclusiveFromTempOpts(context.Background(), temp, dst, CopyOptions{}))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "content", string(data))
}

func TestExclusiveCanceled(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "temp")
	writeFile(t, temp, "content", 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := createExclusiveFromTempOpts(ctx, temp, filepath.Join(root, "dst"), CopyOptions{})
	assert.ErrorIs(t, err, context.Canceled)
}

func TestApplyFileMetadataChownFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can chown to arbitrary uids")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o644)
	info, err := os.Stat(src)
	require.NoError(t, err)
	err = applyFileMetadata(filepath.Join(root, "dst"), info, CopyOptions{PreserveOwner: true})
	assert.Error(t, err)
}

func TestCopyFilePreserveOwnerFailureSentinel(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can chown to arbitrary uids")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	writeFile(t, src, "x", 0o600)
	err := CopyFileWithOptions(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{NoSync: true, PreserveOwner: true})
	assert.NoError(t, err)
}
