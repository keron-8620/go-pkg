//go:build unix

package cryptoutil

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveKeyFile_RejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	require.NoError(t, syscall.Mkfifo(path, 0600))

	_, err := ResolveKeyFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a regular file")
}

func TestResolveKeyFile_AllowsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(target, []byte("key-material"), 0600))

	link := filepath.Join(dir, "link.pem")
	require.NoError(t, os.Symlink(target, link))

	data, err := ResolveKeyFile(link)
	require.NoError(t, err)
	assert.Equal(t, []byte("key-material"), data)
}

func TestResolveKeyFile_RejectsDevice(t *testing.T) {
	_, err := ResolveKeyFile("/dev/null")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a regular file")
}

func TestEncryptFile_RejectsFIFOSource(t *testing.T) {
	fe := newTestEncryptor(t)
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0600))

	err := fe.EncryptFile(context.Background(), fifo, filepath.Join(dir, "out.enc"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)

	err = fe.DecryptFile(context.Background(), fifo, filepath.Join(dir, "out.dec"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)
}
