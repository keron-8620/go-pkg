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

// cancelAfterContext 在前 remaining 次 Err() 调用返回 nil，之后返回 Canceled。
type cancelAfterContext struct {
	context.Context
	remaining int
}

func (c *cancelAfterContext) Err() error {
	if c.remaining <= 0 {
		return context.Canceled
	}
	c.remaining--
	return nil
}

func TestRemoveAllIntermediateCancel(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dir")
	require.NoError(t, os.Mkdir(dir, 0o755))
	writeFile(t, filepath.Join(dir, "a.txt"), "a", 0o644)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	writeFile(t, filepath.Join(dir, "sub", "b.txt"), "b", 0o644)

	// 第 3 次 Err()（removeAll 入口）取消。
	err := RemoveAll(&cancelAfterContext{Context: ctx, remaining: 2}, dir)
	require.ErrorIs(t, err, context.Canceled)

	// 第 4 次 Err()（目录项循环内）取消。
	err = RemoveAll(&cancelAfterContext{Context: ctx, remaining: 3}, dir)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRemoveAllFileRemovePermissionError(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	dir := filepath.Join(root, "locked")
	require.NoError(t, os.Mkdir(dir, 0o755))
	file := filepath.Join(dir, "f.txt")
	writeFile(t, file, "x", 0o644)
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	err := RemoveAll(context.Background(), file)
	require.ErrorContains(t, err, "remove path")
}

func TestRemoveAllNestedUnreadablePropagates(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0o755))
	writeFile(t, filepath.Join(child, "f.txt"), "x", 0o644)
	require.NoError(t, os.Chmod(child, 0o000))
	t.Cleanup(func() { _ = os.Chmod(child, 0o755) })

	err := RemoveAll(context.Background(), root)
	require.ErrorContains(t, err, "read directory entries")
}

func TestRemoveAllDirectoryRemovePermissionError(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	empty := filepath.Join(parent, "empty")
	require.NoError(t, os.MkdirAll(empty, 0o755))
	require.NoError(t, os.Chmod(parent, 0o555))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	err := RemoveAll(context.Background(), empty)
	require.ErrorContains(t, err, "remove directory")
}

func TestRemoveEmptyDirErrorPaths(t *testing.T) {
	skipIfRoot(t)
	root := t.TempDir()

	unreadable := filepath.Join(root, "unreadable")
	require.NoError(t, os.Mkdir(unreadable, 0o755))
	require.NoError(t, os.Chmod(unreadable, 0o000))
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o755) })
	require.ErrorContains(t, RemoveEmptyDir(unreadable), "read directory entries")

	parent := filepath.Join(root, "parent")
	empty := filepath.Join(parent, "empty")
	require.NoError(t, os.MkdirAll(empty, 0o755))
	require.NoError(t, os.Chmod(parent, 0o555))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	require.ErrorContains(t, RemoveEmptyDir(empty), "remove empty directory failed")
}

func TestSafeRemoveAllCwdAndLstatErrors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Chdir(root)
	require.ErrorContains(t, SafeRemoveAll(ctx, "."), "refusing to remove the current working directory")

	file := filepath.Join(root, "file")
	writeFile(t, file, "x", 0o644)
	require.ErrorContains(t, SafeRemoveAll(ctx, filepath.Join(file, "sub")), "inspect path status")
}

func TestReadPrivateKeyFileOpenFailure(t *testing.T) {
	skipIfRoot(t)
	path := filepath.Join(t.TempDir(), "key.pem")
	require.NoError(t, os.WriteFile(path, []byte("data"), 0o600))
	require.NoError(t, os.Chmod(path, 0o000))

	_, err := ReadPrivateKeyFile(path)
	require.ErrorContains(t, err, "open private key file")
}

func TestWritePrivateKeyFileReplaceTargetDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "keys")
	require.NoError(t, os.Mkdir(dir, 0o700))
	target := filepath.Join(dir, "id_ed25519")
	require.NoError(t, os.Mkdir(target, 0o700))

	err := WritePrivateKeyFile(target, []byte("key-data"))
	require.ErrorContains(t, err, "replace private key file")
	assert.NotContains(t, err.Error(), "\n")
}
