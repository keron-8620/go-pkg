//go:build unix

package fileutils

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cancelAfterFirstRead 在第一次 Read 返回数据前取消 ctx，用于确定性地
// 验证复制循环在两次读取之间检查上下文。
type cancelAfterFirstRead struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelAfterFirstRead) Read(p []byte) (int, error) {
	r.reads++
	if r.reads > 1 {
		return 0, errors.New("read after cancellation")
	}
	r.cancel()
	return copy(p, "payload"), nil
}

func TestCopyFileContentCanceledMidway(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	src := &cancelAfterFirstRead{cancel: cancel}
	var dst bytes.Buffer
	err := copyFileContent(ctx, &dst, src)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, src.reads, "取消后不应继续读取源文件")
}

func TestCopyFileContentCanceledBeforeStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	src := &cancelAfterFirstRead{cancel: func() {}}
	err := copyFileContent(ctx, &bytes.Buffer{}, src)
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, src.reads, "入口检查应在任何读取前返回")
}

func TestMkdirExclusive(t *testing.T) {
	base := t.TempDir()

	created, err := mkdirExclusive(filepath.Join(base, "a", "b"), 0o755)
	require.NoError(t, err)
	assert.True(t, created, "首次创建应报告 created=true")
	info, err := os.Stat(filepath.Join(base, "a"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), info.Mode().Perm(), "父目录应为 0755")

	created, err = mkdirExclusive(filepath.Join(base, "a", "b"), 0o755)
	require.NoError(t, err)
	assert.False(t, created, "已存在目录应报告 created=false")

	t.Run("existing file", func(t *testing.T) {
		file := filepath.Join(base, "file")
		require.NoError(t, os.WriteFile(file, []byte("x"), 0o644))
		_, err := mkdirExclusive(file, 0o755)
		require.ErrorIs(t, err, ErrPathExist)
	})

	t.Run("existing symlink", func(t *testing.T) {
		link := filepath.Join(base, "link")
		require.NoError(t, os.Symlink(base, link))
		_, err := mkdirExclusive(link, 0o755)
		require.ErrorIs(t, err, ErrSymlink)
	})
}

func TestCopyDirTypeConflictErrorIsSingleLine(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(src, "entry"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dst, "entry"), []byte("x"), 0o644))

	err := CopyDir(context.Background(), src, dst, true)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrTypeConflict)
	require.ErrorIs(t, err, ErrPathExist)
	assert.NotContains(t, err.Error(), "\n", "多哨兵错误必须保持单行")
}

func TestCopyDirPreservesPreexistingDestinationOnFailure(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	require.NoError(t, os.WriteFile(filepath.Join(src, "aa.txt"), []byte("new"), 0o644))
	require.NoError(t, syscall.Mkfifo(filepath.Join(src, "zz-fifo"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dst, "marker"), []byte("keep"), 0o644))

	err := CopyDir(context.Background(), src, dst, true)
	require.ErrorIs(t, err, ErrNotRegular)
	assert.FileExists(t, filepath.Join(dst, "marker"), "已存在目标中的用户数据不能被清理")
}

func TestSafeRemoveAllSuggestsAllowSystemSubdirs(t *testing.T) {
	if _, err := os.Stat("/usr"); err != nil {
		t.Skip("/usr 不存在，跳过受保护子目录用例")
	}
	victim := filepath.Join("/usr", "fileutils-protected-path-does-not-exist")

	err := SafeRemoveAll(context.Background(), victim)
	require.ErrorIs(t, err, ErrProtectedPath)
	assert.Contains(t, err.Error(), "AllowSystemSubdirs", "错误信息应提示可用选项")
}

func TestJoinedErrorSingleLine(t *testing.T) {
	err := newJoinedError("conflict at /tmp/x", ErrTypeConflict, ErrPathExist)
	require.ErrorIs(t, err, ErrTypeConflict)
	require.ErrorIs(t, err, ErrPathExist)
	assert.Equal(t, "conflict at /tmp/x", err.Error())
	assert.NotContains(t, err.Error(), "\n")
}
