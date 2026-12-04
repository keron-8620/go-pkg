//go:build windows

package serializer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWriteJSONAtomicReadOnlyTargetWindows 锁定 Windows 的只读目标语义：
// MoveFileEx 无法替换只读文件，原子写应失败并保持原内容不变。
func TestWriteJSONAtomicReadOnlyTargetWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readonly.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"old":true}`), 0o644))
	require.NoError(t, os.Chmod(path, 0o444))

	size, err := WriteJSON(path, map[string]bool{"new": true}, WithAtomic(true))
	require.Error(t, err)

	content, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.JSONEq(t, `{"old":true}`, string(content))
}
