package serializer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadYAMLSuccess(t *testing.T) {
	dir := t.TempDir()
	content := []byte("key: value\n")
	path := createFile(t, dir, "config.yaml", content)

	var got map[string]string
	result, err := ReadYAML(path, &got)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, path, result.FilePath)
	require.Equal(t, int64(len(content)), result.Size)
	require.True(t, result.Success)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestReadYAMLMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")

	var got any
	result, err := ReadYAML(path, &got)
	require.Error(t, err)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.NotNil(t, result)
	require.False(t, result.Success)
	require.NotEmpty(t, result.Error)
}

func TestReadYAMLEmptyAndWhitespace(t *testing.T) {
	cases := map[string][]byte{
		"empty":      {},
		"whitespace": []byte(" \n\t"),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "empty.yaml", content)

			var got any
			result, err := ReadYAML(path, &got)
			require.ErrorContains(t, err, "YAML文件为空")
			require.NotNil(t, result)
			require.False(t, result.Success)
		})
	}
}

func TestReadYAMLInvalidContent(t *testing.T) {
	path := createFile(t, t.TempDir(), "invalid.yaml", []byte("key: [\n"))

	var got any
	result, err := ReadYAML(path, &got)
	require.ErrorContains(t, err, "解析YAML文件失败")
	require.NotNil(t, result)
	require.False(t, result.Success)
}

func TestReadYAMLReceiverValidation(t *testing.T) {
	path := createFile(t, t.TempDir(), "valid.yaml", []byte("key: value\n"))

	var nilPointer *map[string]string

	cases := map[string]any{
		"nil interface":     nil,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
	}

	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := ReadYAML(path, target)
			require.Error(t, err)
			require.NotNil(t, result)
			require.False(t, result.Success)
		})
	}
}

func TestReadYAMLContextAndTimeout(t *testing.T) {
	path := createFile(t, t.TempDir(), "context.yaml", []byte("key: value\n"))

	var got any
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := ReadYAML(path, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, result)

	result, err = ReadYAML(path, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotNil(t, result)

	result, err = ReadYAMLWithTimeout(path, &got, 0)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotNil(t, result)
}

func TestReadYAMLMaxFileSize(t *testing.T) {
	path := createFile(t, t.TempDir(), "large.yaml", []byte("key: value\n"))

	var got any
	result, err := ReadYAML(path, &got, WithMaxFileSize(4))
	require.ErrorContains(t, err, "超过限制")
	require.NotNil(t, result)
	require.False(t, result.Success)
}

func TestReadYAMLWithTimeoutSuccess(t *testing.T) {
	path := createFile(t, t.TempDir(), "timeout.yaml", []byte("key: value\n"))

	var got map[string]string
	result, err := ReadYAMLWithTimeout(path, &got, time.Second)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "value", got["key"])
}

func TestWriteYAMLSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")

	result, err := WriteYAML(path, map[string]string{"key": "value"})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, path, result.FilePath)
	require.True(t, result.Success)
	require.Empty(t, result.Error)

	content := mustReadFile(t, path)
	require.Equal(t, "key: value\n", string(content))
	require.Equal(t, int64(len(content)), result.Size)
}

func TestWriteYAMLAtomicAndDirect(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")

			result, err := WriteYAML(path, map[string]int{"value": 1}, WithAtomic(atomic))
			require.NoError(t, err)
			require.NotNil(t, result)
			require.True(t, result.Success)

			var got map[string]int
			require.NoError(t, readYAMLFile(t, path, &got))
			require.Equal(t, map[string]int{"value": 1}, got)
		})
	}
}

func TestWriteYAMLPreservesExistingMode(t *testing.T) {
	skipOnWindows(t)

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "mode.yaml", []byte("old: true\n"))
			require.NoError(t, os.Chmod(path, 0o600))

			_, err := WriteYAML(path, map[string]bool{"new": true}, WithAtomic(atomic))
			require.NoError(t, err)

			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		})
	}
}

func TestWriteYAMLFileModes(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()

	direct := filepath.Join(dir, "direct.yaml")
	_, err := WriteYAML(direct, map[string]int{"a": 1}, WithFileMode(0o600))
	require.NoError(t, err)
	info, err := os.Stat(direct)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	atomic := filepath.Join(dir, "atomic.yaml")
	_, err = WriteYAML(atomic, map[string]int{"a": 1}, WithAtomic(true), WithFileMode(0o600))
	require.NoError(t, err)
	info, err = os.Stat(atomic)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	atomicDefault := filepath.Join(dir, "atomic-default.yaml")
	_, err = WriteYAML(atomicDefault, map[string]int{"a": 1}, WithAtomic(true))
	require.NoError(t, err)
	info, err = os.Stat(atomicDefault)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "原子写新文件应精确使用 FileMode")
}

func TestWriteYAMLFollowsSymlink(t *testing.T) {
	skipOnWindows(t)

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target := createFile(t, dir, "target.yaml", []byte("old: true\n"))
			link := filepath.Join(dir, "link.yaml")

			if err := os.Symlink(target, link); err != nil {
				t.Skipf("无法创建符号链接: %v", err)
			}

			_, err := WriteYAML(link, map[string]bool{"new": true}, WithAtomic(atomic))
			require.NoError(t, err)

			info, err := os.Lstat(link)
			require.NoError(t, err)
			require.NotZero(t, info.Mode()&os.ModeSymlink, "链接本身应保持为符号链接")

			var got map[string]bool
			require.NoError(t, readYAMLFile(t, target, &got))
			require.Equal(t, map[string]bool{"new": true}, got)
		})
	}
}

func TestWriteYAMLDanglingSymlink(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	link := filepath.Join(dir, "dangling.yaml")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing.yaml"), link))

	_, err := WriteYAML(link, map[string]int{"a": 1}, WithAtomic(true))
	require.Error(t, err)

	_, statErr := os.Lstat(filepath.Join(dir, "missing.yaml"))
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestWriteYAMLAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "concurrent.yaml")

	const workers = 100

	var waitGroup sync.WaitGroup

	errCh := make(chan error, workers)

	for i := range workers {
		waitGroup.Add(1)

		go func(value int) {
			defer waitGroup.Done()

			if _, err := WriteYAML(path, map[string]int{"worker": value}, WithAtomic(true)); err != nil {
				errCh <- err
			}
		}(i)
	}

	waitGroup.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}

	var got map[string]int
	require.NoError(t, readYAMLFile(t, path, &got))
	require.Contains(t, got, "worker")
	assertNoTempFiles(t, dir, "concurrent.yaml")
}

func TestWriteYAMLMaxFileSizePreservesFile(t *testing.T) {
	path := createFile(t, t.TempDir(), "limit.yaml", []byte("keep: true\n"))

	result, err := WriteYAML(path, map[string]string{"key": "value"}, WithMaxFileSize(4))
	require.ErrorContains(t, err, "超过限制")
	require.NotNil(t, result)
	require.False(t, result.Success)
	require.Equal(t, "keep: true\n", string(mustReadFile(t, path)))
}

func TestWriteYAMLMarshalFailurePreservesFile(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "keep.yaml", []byte("keep: true\n"))

			result, err := WriteYAML(path, make(chan int), WithAtomic(atomic))
			require.ErrorContains(t, err, "序列化YAML数据失败")
			require.NotNil(t, result)
			require.False(t, result.Success)

			require.Equal(t, "keep: true\n", string(mustReadFile(t, path)))
		})
	}
}

func TestWriteYAMLCanceledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canceled.yaml")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := WriteYAML(path, map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, result)
	require.False(t, result.Success)

	_, statErr := os.Stat(path)
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestWriteYAMLWithTimeoutSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timeout.yaml")

	result, err := WriteYAMLWithTimeout(path, map[string]string{"key": "value"}, time.Second)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, strings.Contains(string(mustReadFile(t, path)), "key: value"))
}

func TestWriteYAMLRejectsInvalidPath(t *testing.T) {
	dir := t.TempDir()

	for name, path := range map[string]string{
		"empty": "",
		"blank": "   ",
	} {
		t.Run(name, func(t *testing.T) {
			result, err := WriteYAML(path, map[string]int{"a": 1})
			require.Error(t, err)
			require.NotNil(t, result)
		})
	}

	_, err := WriteYAML(filepath.Join(dir, "bad\x00name.yaml"), map[string]int{"a": 1})
	require.Error(t, err)
}

func TestMarshalYAML(t *testing.T) {
	encoded, result, err := MarshalYAML(map[string]string{"key": "value"})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "key: value\n", string(encoded))
	require.Equal(t, int64(len(encoded)), result.Size)
	require.True(t, result.Success)
	require.Empty(t, result.FilePath)
}

func TestMarshalYAMLError(t *testing.T) {
	encoded, result, err := MarshalYAML(make(chan int))
	require.ErrorContains(t, err, "序列化YAML数据失败")
	require.Nil(t, encoded)
	require.NotNil(t, result)
	require.False(t, result.Success)
	require.NotEmpty(t, result.Error)
}

func TestMarshalYAMLContextAndTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	encoded, result, err := MarshalYAML(map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, encoded)
	require.NotNil(t, result)

	_, result, err = MarshalYAML(map[string]int{"a": 1}, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotNil(t, result)
}

func TestUnmarshalYAML(t *testing.T) {
	var got map[string]string

	result, err := UnmarshalYAML([]byte("key: value\n"), &got)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.Success)
	require.Equal(t, int64(len("key: value\n")), result.Size)
	require.Equal(t, "value", got["key"])
}

func TestUnmarshalYAMLEmptyData(t *testing.T) {
	for name, data := range map[string][]byte{
		"nil":        nil,
		"empty":      {},
		"whitespace": []byte(" \n\t"),
	} {
		t.Run(name, func(t *testing.T) {
			var got any

			result, err := UnmarshalYAML(data, &got)
			require.ErrorContains(t, err, "YAML数据不能为空")
			require.NotNil(t, result)
			require.False(t, result.Success)
		})
	}
}

func TestUnmarshalYAMLInvalidData(t *testing.T) {
	var got any

	result, err := UnmarshalYAML([]byte("key: [\n"), &got)
	require.ErrorContains(t, err, "反序列化YAML数据失败")
	require.NotNil(t, result)
	require.False(t, result.Success)
}

func TestUnmarshalYAMLReceiverValidation(t *testing.T) {
	var nilPointer *map[string]string

	for name, target := range map[string]any{
		"nil interface":     nil,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
	} {
		t.Run(name, func(t *testing.T) {
			result, err := UnmarshalYAML([]byte("key: value\n"), target)
			require.Error(t, err)
			require.NotNil(t, result)
			require.False(t, result.Success)
		})
	}
}

func TestUnmarshalYAMLContextAndTimeout(t *testing.T) {
	data := []byte("key: value\n")
	var got map[string]string

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := UnmarshalYAML(data, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.NotNil(t, result)

	result, err = UnmarshalYAML(data, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotNil(t, result)
}

func readYAMLFile(t *testing.T, path string, v any) error {
	t.Helper()

	_, err := ReadYAML(path, v)

	return err
}
