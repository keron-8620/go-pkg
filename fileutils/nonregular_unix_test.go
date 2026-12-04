//go:build unix

package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCopyFileRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	err := CopyFile(context.Background(), fifo, filepath.Join(dir, "dst"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a regular file")
}

func TestCopyDirRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600))

	err := CopyDir(context.Background(), src, filepath.Join(dir, "dst"), true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported file type")
}

func TestCopyDirCleansNewDestinationOnFailure(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644))
	require.NoError(t, syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600))

	dst := filepath.Join(dir, "dst")
	err := CopyDir(context.Background(), src, dst, true)
	require.Error(t, err)
	_, statErr := os.Stat(dst)
	require.True(t, os.IsNotExist(statErr), "newly created destination must be removed on failure")
}

func TestSyncNewFilesCleansNewDestinationOnFailure(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(src, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644))
	require.NoError(t, syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600))

	dst := filepath.Join(dir, "dst")
	_, err := SyncNewFiles(context.Background(), src, dst, true)
	require.Error(t, err)
	_, statErr := os.Stat(dst)
	require.True(t, os.IsNotExist(statErr), "newly created destination must be removed on failure")
}
