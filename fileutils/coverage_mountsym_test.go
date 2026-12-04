//go:build linux

package fileutils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMountTargetsResolvesSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(target, link))

	targets := mountTargets(link)
	assert.Contains(t, targets, link)
	assert.Contains(t, targets, target)

	mountinfo := "1 0 0:1 / " + target + " rw - tmpfs tmpfs rw\n"
	mp, ok := mountPointWithinIn(mountinfo, link)
	assert.True(t, ok)
	assert.Equal(t, target, mp)
}
