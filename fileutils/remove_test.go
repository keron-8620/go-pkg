package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemove(t *testing.T) {

	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	// 创建临时文件
	tempFile, err := os.CreateTemp(tempDir, "test")
	require.NoError(t, err)
	tempFilePath := tempFile.Name()
	_ = tempFile.Close()

	// 测试删除文件
	err = Remove(tempFilePath)
	assert.NoError(t, err)

	// 验证文件已删除
	exists, err := pathExists(tempFilePath)
	assert.NoError(t, err)
	assert.False(t, exists)

	// 测试删除不存在的文件
	err = Remove(tempFilePath)
	assert.NoError(t, err)

	// 创建空目录
	emptyDir := filepath.Join(tempDir, "empty")
	err = os.Mkdir(emptyDir, 0755)
	require.NoError(t, err)

	// 测试删除空目录
	err = Remove(emptyDir)
	assert.NoError(t, err)

	// 验证目录已删除
	exists, err = pathExists(emptyDir)
	assert.NoError(t, err)
	assert.False(t, exists)
}

func TestRemoveAll(t *testing.T) {
	ctx := context.Background()

	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	// 创建目录结构
	testDir := filepath.Join(tempDir, "test")
	err = os.Mkdir(testDir, 0755)
	require.NoError(t, err)

	// 在目录中创建文件
	testFile, err := os.CreateTemp(testDir, "test")
	require.NoError(t, err)
	_ = testFile.Close()

	// 创建子目录
	subdir := filepath.Join(testDir, "subdir")
	err = os.Mkdir(subdir, 0755)
	require.NoError(t, err)

	// 在子目录中创建文件
	subFile, err := os.CreateTemp(subdir, "test")
	require.NoError(t, err)
	_ = subFile.Close()

	// 测试递归删除目录
	err = RemoveAll(ctx, testDir)
	assert.NoError(t, err)

	// 验证目录已删除
	exists, err := pathExists(testDir)
	assert.NoError(t, err)
	assert.False(t, exists)

	// 测试删除不存在的目录
	err = RemoveAll(ctx, testDir)
	assert.NoError(t, err)
}

func TestSafeRemoveAll(t *testing.T) {
	ctx := context.Background()

	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	// 测试删除安全路径
	testDir := filepath.Join(tempDir, "test")
	err = os.Mkdir(testDir, 0755)
	require.NoError(t, err)

	err = SafeRemoveAll(ctx, testDir)
	assert.NoError(t, err)

	// 验证目录已删除
	exists, err := pathExists(testDir)
	assert.NoError(t, err)
	assert.False(t, exists)

	// 测试删除系统路径（应该失败）
	err = SafeRemoveAll(ctx, "/")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "safety check failed, refusing to remove a protected system path")

	// 测试删除系统路径的子目录（应该失败）
	err = SafeRemoveAll(ctx, "/usr/test")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "safety check failed, refusing to remove a subdirectory of a protected system path")
}

func TestRemoveEmptyDir(t *testing.T) {

	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "test")
	require.NoError(t, err)
	defer func() { _ = os.RemoveAll(tempDir) }()

	// 创建空目录
	emptyDir := filepath.Join(tempDir, "empty")
	err = os.Mkdir(emptyDir, 0755)
	require.NoError(t, err)

	// 测试删除空目录
	err = RemoveEmptyDir(emptyDir)
	assert.NoError(t, err)

	// 验证目录已删除
	exists, err := pathExists(emptyDir)
	assert.NoError(t, err)
	assert.False(t, exists)

	// 创建非空目录
	nonEmptyDir := filepath.Join(tempDir, "nonempty")
	err = os.Mkdir(nonEmptyDir, 0755)
	require.NoError(t, err)

	// 在目录中创建文件
	_, err = os.CreateTemp(nonEmptyDir, "test")
	require.NoError(t, err)

	// 测试删除非空目录（应该失败）
	err = RemoveEmptyDir(nonEmptyDir)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "remove empty directory failed")
}

func TestDarwinProtectedPaths(t *testing.T) {
	protected := []string{
		"/System",
		"/System/Library",
		"/Library",
		"/Applications",
		"/private",
		"/private/var",
		"/private/etc",
		"/Users",
		"/USERS/john", // macOS 文件系统大小写不敏感，必须同样保护
		"/users/john",
		"/Volumes/disk",
		"/cores",
		"/bin",
		"/usr/local",
	}
	for _, p := range protected {
		err := rejectUnsafeRemovePathFor(p, "darwin")
		require.Error(t, err, "path %q must be protected on darwin", p)
		assert.Contains(t, err.Error(), "safety check failed")
	}
	require.NoError(t, rejectUnsafeRemovePathFor("/data/project", "darwin"))
	require.NoError(t, rejectUnsafeRemovePathFor("/private/var/folders/xy/T/fileutils", "darwin"))
	require.NoError(t, rejectUnsafeRemovePathFor("/tmp/fileutils", "darwin"))
}

func TestLinuxProtectedSubtrees(t *testing.T) {
	protected := []string{
		"/home/user",
		"/home/user/project",
		"/root/.ssh",
		"/root/.ssh/id_ed25519",
		"/opt/app",
		"/srv/data",
	}
	for _, p := range protected {
		err := rejectUnsafeRemovePathFor(p, "linux")
		require.Error(t, err, "path %q must be protected on linux", p)
		assert.Contains(t, err.Error(), "safety check failed")
	}
	require.NoError(t, rejectUnsafeRemovePathFor("/tmp/scratch", "linux"))
	require.NoError(t, rejectUnsafeRemovePathFor("/data/project", "linux"))
}

func TestRemoveAllRejectsCwd(t *testing.T) {
	err := RemoveAll(context.Background(), ".")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "current working directory")
}
