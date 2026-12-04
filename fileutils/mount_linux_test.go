//go:build linux

package fileutils

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
