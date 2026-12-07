//go:build linux

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMountPointWithinIn(t *testing.T) {
	sample := "" +
		"25 1 0:24 / / rw,relatime - overlay overlay rw\n" +
		"36 25 0:35 / /mnt/data\\040disk rw - ext4 /dev/sdb1 rw\n" +
		"37 25 0:36 / /mnt/back\\134slash rw - ext4 /dev/sdc1 rw\n"

	tests := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{name: "exact", path: "/mnt/data disk", want: "/mnt/data disk", ok: true},
		{name: "ancestor contains mountpoint", path: "/mnt", want: "/mnt/data disk", ok: true},
		{name: "inside mount has no nested mountpoint", path: "/mnt/data disk/sub", ok: false},
		{name: "sibling prefix", path: "/mnt/data disk2", ok: false},
		{name: "outside", path: "/tmp", ok: false},
		{name: "root", path: "/", want: "/", ok: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := mountPointWithinIn(sample, tc.path)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}

	_, ok := mountPointWithinIn("", "/")
	assert.False(t, ok)
}

// 挂载表不可读时必须 fail-closed：返回错误而不是把“无法确认”当成“没有挂载点”。
func TestMountPointWithinReadFailure(t *testing.T) {
	original := mountInfoPath
	mountInfoPath = filepath.Join(t.TempDir(), "missing-mountinfo")
	t.Cleanup(func() { mountInfoPath = original })

	mountPoint, found, err := mountPointWithin(t.TempDir())
	require.Error(t, err)
	assert.Empty(t, mountPoint)
	assert.False(t, found)
}

// SafeRemoveAll 在挂载表不可读时拒绝删除，避免递归清空可能挂着其他文件
// 系统的目录。
func TestSafeRemoveAllFailsClosedWhenMountTableUnreadable(t *testing.T) {
	original := mountInfoPath
	mountInfoPath = filepath.Join(t.TempDir(), "missing-mountinfo")
	t.Cleanup(func() { mountInfoPath = original })

	target := filepath.Join(t.TempDir(), "target")
	require.NoError(t, os.MkdirAll(filepath.Join(target, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(target, "sub", "f.txt"), []byte("keep"), 0o644))

	err := SafeRemoveAll(context.Background(), target)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrProtectedPath)

	data, readErr := os.ReadFile(filepath.Join(target, "sub", "f.txt"))
	require.NoError(t, readErr, "挂载表不可读时不应删除任何内容")
	assert.Equal(t, "keep", string(data))
}
