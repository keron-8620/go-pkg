package fileutils

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadPrivateKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "id_rsa")
	content := []byte("-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----\n")
	require.NoError(t, os.WriteFile(path, content, 0o600))

	data, err := ReadPrivateKeyFile(path)
	require.NoError(t, err)
	assert.Equal(t, content, data)

	require.NoError(t, os.Chmod(path, 0o644))
	_, err = ReadPrivateKeyFile(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "permissions too permissive")

	require.NoError(t, os.Chmod(path, 0o400))
	_, err = ReadPrivateKeyFile(path)
	require.NoError(t, err)
}

func TestReadPrivateKeyFileRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	require.NoError(t, os.WriteFile(target, []byte("key"), 0o600))
	require.NoError(t, os.Symlink(target, link))

	_, err := ReadPrivateKeyFile(link)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symlink")
}

func TestReadPrivateKeyFileRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadPrivateKeyFile(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "regular file")
}

func TestWritePrivateKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "id_rsa")
	require.NoError(t, WritePrivateKeyFile(path, []byte("secret")))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	data, err := ReadPrivateKeyFile(path)
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), data)
}

func TestWritePrivateKeyFileEmptyData(t *testing.T) {
	err := WritePrivateKeyFile(filepath.Join(t.TempDir(), "id_rsa"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private key content cannot be empty")
}

func TestWritePrivateKeyFileExistingDirNotTightened(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.Chmod(dir, 0o755))

	require.NoError(t, WritePrivateKeyFile(filepath.Join(dir, "id_rsa"), []byte("secret")))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(),
		"existing directory must not be chmod'ed by WritePrivateKeyFile")
}

func TestWritePrivateKeyFileRejectsSymlinkDir(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(realDir, 0o755))
	require.NoError(t, os.Chmod(realDir, 0o755))
	linkDir := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(realDir, linkDir))

	err := WritePrivateKeyFile(filepath.Join(linkDir, "id_rsa"), []byte("secret"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symlink")
	info, statErr := os.Stat(realDir)
	require.NoError(t, statErr)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(),
		"symlinked containing directory must not be chmod'ed")
	_, keyErr := os.Stat(filepath.Join(realDir, "id_rsa"))
	assert.True(t, os.IsNotExist(keyErr), "key must not be written through a symlinked directory")
}

func TestWritePrivateKeyFileNewDirTightened(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "keys")
	require.NoError(t, WritePrivateKeyFile(filepath.Join(dir, "id_rsa"), []byte("secret")))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

// Lstat 与 Open 之间路径被换成 FIFO 时，O_NONBLOCK 必须让 open 立即返回；
// 否则 ReadPrivateKeyFile 会无限挂起。真正的 TOCTOU 难以稳定复现，这里直接
// 锁定 openPrivateKey 的打开标志契约。
func TestOpenPrivateKeyNonBlockingOnFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))

	done := make(chan error, 1)
	go func() {
		f, err := openPrivateKey(fifo)
		if f != nil {
			_ = f.Close()
		}
		done <- err
	}()

	select {
	case err := <-done:
		require.NoError(t, err, "opening an empty FIFO read-only with O_NONBLOCK succeeds")
	case <-time.After(3 * time.Second):
		t.Fatal("openPrivateKey blocked on a FIFO; O_NONBLOCK regression")
	}
}
