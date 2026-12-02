package serializer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// createFile 在 dir 下创建（可能包含子目录的）测试文件。
func createFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()

	path := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, data, 0o600))

	return path
}

// mustReadFile 读取文件，失败时终止测试。
func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	return data
}

// skipOnWindows 跳过依赖 Unix 权限/符号链接语义的测试。
func skipOnWindows(t *testing.T) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("Windows 不适用 Unix 权限/符号链接语义")
	}
}

// assertNoTempFiles 断言目录中没有残留的本包临时文件。
func assertNoTempFiles(t *testing.T, dir, base string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		require.NotContains(t, entry.Name(), "."+base+".tmp-", "存在残留临时文件: %s", entry.Name())
	}
}
