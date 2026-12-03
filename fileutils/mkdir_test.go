package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMkdir(t *testing.T) {
	ctx := context.Background()

	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	newDir := filepath.Join(tempDir, "newdir")
	err = Mkdir(ctx, newDir, 0o755)
	assert.NoError(t, err)

	exists, err := pathExists(newDir)
	assert.NoError(t, err)
	assert.True(t, exists)

	// 已存在目录重复创建应成功。
	err = Mkdir(ctx, newDir, 0o755)
	assert.NoError(t, err)

	// 路径存在但不是目录。
	tempFile, err := os.CreateTemp(tempDir, "file")
	require.NoError(t, err)
	filePath := tempFile.Name()
	_ = tempFile.Close()

	err = Mkdir(ctx, filePath, 0o755)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "路径已存在但不是目录")
	assert.ErrorIs(t, err, ErrPathExist)

	// 取消上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	assert.ErrorIs(t, Mkdir(canceled, filepath.Join(tempDir, "x"), 0o755), context.Canceled)
}

func TestMkdirAll(t *testing.T) {
	ctx := context.Background()

	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	deepDir := filepath.Join(tempDir, "a", "b", "c")
	err = MkdirAll(ctx, deepDir, 0o755)
	assert.NoError(t, err)

	exists, err := pathExists(deepDir)
	assert.NoError(t, err)
	assert.True(t, exists)

	err = MkdirAll(ctx, deepDir, 0o755)
	assert.NoError(t, err)

	// 路径存在但不是目录。
	filePath := filepath.Join(tempDir, "plain-file")
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o600))
	err = MkdirAll(ctx, filePath, 0o755)
	assert.ErrorIs(t, err, ErrPathExist)
	assert.Contains(t, err.Error(), "路径已存在但不是目录")

	// 取消上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	assert.ErrorIs(t, MkdirAll(canceled, filepath.Join(tempDir, "y"), 0o755), context.Canceled)
}

func TestEnsureParentDir(t *testing.T) {
	ctx := context.Background()

	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	testPath := filepath.Join(tempDir, "subdir", "file.txt")
	err = EnsureParentDir(ctx, testPath)
	assert.NoError(t, err)

	subdirPath := filepath.Join(tempDir, "subdir")
	exists, err := pathExists(subdirPath)
	assert.NoError(t, err)
	assert.True(t, exists)

	info, err := os.Stat(subdirPath)
	assert.NoError(t, err)
	assert.True(t, info.IsDir())
	// 父目录权限固定 0755（仅受 umask 收紧，不会放宽）。
	assert.Zero(t, info.Mode().Perm()&0o022, "父目录不应对 group/other 可写")

	err = EnsureParentDir(ctx, testPath)
	assert.NoError(t, err)

	// 取消上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = EnsureParentDir(canceled, filepath.Join(tempDir, "z", "file.txt"))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestMkdirRejectsUnsafePath(t *testing.T) {
	ctx := context.Background()
	err := Mkdir(ctx, "../escape", 0o755)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "父目录引用")

	err = MkdirAll(ctx, "../escape/deep", 0o755)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "父目录引用")
}

func TestMkdirRejectsSymlinkToDirectory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	require.NoError(t, os.Mkdir(target, 0o755))
	link := filepath.Join(root, "link")
	require.NoError(t, os.Symlink("target", link))

	err := Mkdir(context.Background(), link, 0o755)
	assert.ErrorIs(t, err, ErrPathExist)
}
