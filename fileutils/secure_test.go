package fileutils

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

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
	if runtime.GOOS != "windows" {
		_, err = ReadPrivateKeyFile(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "权限过宽")
	}

	require.NoError(t, os.Chmod(path, 0o400))
	_, err = ReadPrivateKeyFile(path)
	require.NoError(t, err)
}

func TestReadPrivateKeyFileRejectsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")
	require.NoError(t, os.WriteFile(target, []byte("key"), 0o600))
	require.NoError(t, os.Symlink(target, link))

	_, err := ReadPrivateKeyFile(link)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "符号链接")
}

func TestReadPrivateKeyFileRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadPrivateKeyFile(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "普通文件")
}

func TestWritePrivateKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "id_rsa")
	require.NoError(t, WritePrivateKeyFile(path, []byte("secret")))
	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	data, err := ReadPrivateKeyFile(path)
	require.NoError(t, err)
	assert.Equal(t, []byte("secret"), data)
}

func TestWritePrivateKeyFileEmptyData(t *testing.T) {
	err := WritePrivateKeyFile(filepath.Join(t.TempDir(), "id_rsa"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "私钥内容不能为空")
}

func TestWritePrivateKeyFileExistingDirNotTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses ACLs, not Unix mode bits")
	}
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
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	require.NoError(t, os.Mkdir(realDir, 0o755))
	require.NoError(t, os.Chmod(realDir, 0o755))
	linkDir := filepath.Join(root, "link")
	require.NoError(t, os.Symlink(realDir, linkDir))

	err := WritePrivateKeyFile(filepath.Join(linkDir, "id_rsa"), []byte("secret"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "符号链接")
	info, statErr := os.Stat(realDir)
	require.NoError(t, statErr)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(),
		"symlinked containing directory must not be chmod'ed")
	_, keyErr := os.Stat(filepath.Join(realDir, "id_rsa"))
	assert.True(t, os.IsNotExist(keyErr), "key must not be written through a symlinked directory")
}

func TestWritePrivateKeyFileNewDirTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses ACLs, not Unix mode bits")
	}
	dir := filepath.Join(t.TempDir(), "new", "keys")
	require.NoError(t, WritePrivateKeyFile(filepath.Join(dir, "id_rsa"), []byte("secret")))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}
