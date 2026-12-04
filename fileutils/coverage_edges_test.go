//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPathValidationOnQuickAPIs(t *testing.T) {
	_, err := GetFileInfo("")
	assert.Error(t, err)
	assert.Error(t, EnsureParentDir(""))
	_, err = ListFileInfo(context.Background(), "")
	assert.Error(t, err)
	assert.Error(t, Mkdir("", 0o755))
	assert.Error(t, MkdirAll("", 0o755))
	assert.Error(t, Remove(""))
	assert.Error(t, RemoveAll(context.Background(), ""))
}

func TestResolvedPathRoot(t *testing.T) {
	assert.Equal(t, "/", resolvedPath("/"))
}

func TestListFileInfoCanceledAndDepth(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "f")
	writeFile(t, path, "x", 0o644)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := listFileInfo(canceled, path, 0)
	assert.ErrorIs(t, err, context.Canceled)
	_, err = listFileInfo(context.Background(), path, maxTreeDepth)
	assert.ErrorContains(t, err, "depth limit exceeded")
}

func TestQuickAPIsPermissionErrors(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	secret := filepath.Join(root, "secret")
	require.NoError(t, os.Mkdir(secret, 0o000))
	t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })
	child := filepath.Join(secret, "child")

	_, err := GetFileInfo(child)
	assert.Error(t, err)

	err = Mkdir(child, 0o755)
	assert.Error(t, err)

	err = EnsureParentDir(filepath.Join(child, "x"))
	assert.Error(t, err)
}
