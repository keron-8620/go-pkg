package serializer

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadJSONSuccess(t *testing.T) {
	dir := t.TempDir()
	content := []byte(`{"key":"value"}`)
	path := createFile(t, dir, "config.json", content)

	var got map[string]string
	size, err := ReadJSON(path, &got)
	require.NoError(t, err)
	require.Equal(t, int64(len(content)), size)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestReadJSONRelativePath(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "relative.json", []byte(`{"ok":true}`))

	wd, err := os.Getwd()
	require.NoError(t, err)

	rel, err := filepath.Rel(wd, path)
	require.NoError(t, err)

	var got map[string]bool
	_, err = ReadJSON(rel, &got)
	if err != nil {
		if runtime.GOOS == "windows" {
			// Windows 跨卷时无法构造可用的相对路径。
			t.Skipf("相对路径不可用: %v", err)
		}
		t.Fatalf("相对路径读取失败: %v", err)
	}
	require.True(t, got["ok"])
}

func TestReadJSONMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")

	var got any
	_, err := ReadJSON(path, &got)
	require.Error(t, err)
	require.ErrorIs(t, err, fs.ErrNotExist)
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, path, pathErr.Path)
}

func TestReadJSONEmptyAndWhitespace(t *testing.T) {
	cases := map[string][]byte{
		"empty":      {},
		"whitespace": []byte(" \n\t"),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "empty.json", content)

			var got any
			_, err := ReadJSON(path, &got)
			require.ErrorIs(t, err, ErrEmptyFile)
		})
	}
}

func TestReadJSONInvalidContent(t *testing.T) {
	path := createFile(t, t.TempDir(), "invalid.json", []byte(`{"key":`))

	var got any
	_, err := ReadJSON(path, &got)
	require.ErrorContains(t, err, "unmarshal JSON")

	var syntaxErr *json.SyntaxError
	require.ErrorAs(t, err, &syntaxErr)
}

func TestReadJSONReceiverValidation(t *testing.T) {
	path := createFile(t, t.TempDir(), "valid.json", []byte(`{"key":"value"}`))

	var nilPointer *map[string]string
	var nilMap map[string]string

	cases := map[string]any{
		"nil interface":     nil,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
		"typed nil map":     nilMap,
	}

	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ReadJSON(path, target)
			require.Error(t, err)
		})
	}
}

func TestReadJSONContextAndTimeout(t *testing.T) {
	path := createFile(t, t.TempDir(), "context.json", []byte(`{"key":"value"}`))

	var got any
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ReadJSON(path, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	_, err = ReadJSON(path, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = ReadJSONWithTimeout(path, &got, 0)
	require.NoError(t, err)

	_, err = ReadJSONWithTimeout(path, &got, -time.Second)
	require.NoError(t, err)
}

func TestReadJSONNullIntoMap(t *testing.T) {
	path := createFile(t, t.TempDir(), "null.json", []byte("null"))

	got := map[string]string{"stale": "value"}
	_, err := ReadJSON(path, &got)
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestReadJSONMaxFileSize(t *testing.T) {
	content := []byte(`{"key":"value"}`)
	path := createFile(t, t.TempDir(), "large.json", content)

	var got any
	size, err := ReadJSON(path, &got, WithMaxFileSize(4))
	require.ErrorContains(t, err, "exceeds limit")
	require.Equal(t, int64(len(content)), size, "错误路径也应保留已获知的大小")
}

func TestWriteJSONSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")

	size, err := WriteJSON(path, map[string]string{"key": "value"})
	require.NoError(t, err)
	require.Equal(t, int64(len(`{"key":"value"}`)), size)

	content := mustReadFile(t, path)
	require.Equal(t, []byte(`{"key":"value"}`), content)
	require.NotContains(t, string(content), "\n", "WriteJSON 不应追加尾部换行")
}

func TestWriteJSONAtomicAndDirect(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")

			_, err := WriteJSON(path, map[string]int{"value": 1}, WithAtomic(atomic))
			require.NoError(t, err)

			var got map[string]int
			require.NoError(t, json.Unmarshal(mustReadFile(t, path), &got))
			require.Equal(t, map[string]int{"value": 1}, got)
		})
	}
}

func TestWriteJSONPreservesExistingMode(t *testing.T) {
	skipOnWindows(t)

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "mode.json", []byte(`{"old":true}`))
			require.NoError(t, os.Chmod(path, 0o600))

			_, err := WriteJSON(path, map[string]bool{"new": true}, WithAtomic(atomic))
			require.NoError(t, err)

			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		})
	}
}

func TestWriteJSONFileModes(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()

	direct := filepath.Join(dir, "direct.json")
	_, err := WriteJSON(direct, map[string]int{"a": 1}, WithFileMode(0o600))
	require.NoError(t, err)
	info, err := os.Stat(direct)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	atomic := filepath.Join(dir, "atomic.json")
	_, err = WriteJSON(atomic, map[string]int{"a": 1}, WithAtomic(true), WithFileMode(0o600))
	require.NoError(t, err)
	info, err = os.Stat(atomic)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	atomicDefault := filepath.Join(dir, "atomic-default.json")
	_, err = WriteJSON(atomicDefault, map[string]int{"a": 1}, WithAtomic(true))
	require.NoError(t, err)
	info, err = os.Stat(atomicDefault)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "原子写新文件应精确使用 FileMode")
}

func TestWriteJSONCreatesDirectoriesWithMode(t *testing.T) {
	skipOnWindows(t)

	path := filepath.Join(t.TempDir(), "a", "b", "config.json")
	_, err := WriteJSON(path, map[string]int{"a": 1}, WithDirMode(0o700))
	require.NoError(t, err)

	info, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestWriteJSONFollowsSymlink(t *testing.T) {
	skipOnWindows(t)

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target := createFile(t, dir, "target.json", []byte(`{"old":true}`))
			link := filepath.Join(dir, "link.json")

			if err := os.Symlink(target, link); err != nil {
				t.Skipf("无法创建符号链接: %v", err)
			}

			_, err := WriteJSON(link, map[string]bool{"new": true}, WithAtomic(atomic))
			require.NoError(t, err)

			info, err := os.Lstat(link)
			require.NoError(t, err)
			require.NotZero(t, info.Mode()&os.ModeSymlink, "链接本身应保持为符号链接")

			require.JSONEq(t, `{"new":true}`, string(mustReadFile(t, target)))
		})
	}
}

func TestWriteJSONDanglingSymlink(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	link := filepath.Join(dir, "dangling.json")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing.json"), link))

	_, err := WriteJSON(link, map[string]int{"a": 1}, WithAtomic(true))
	require.Error(t, err)

	_, statErr := os.Lstat(filepath.Join(dir, "missing.json"))
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestWriteJSONAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "concurrent.json")

	const workers = 100

	var waitGroup sync.WaitGroup

	errCh := make(chan error, workers)

	for i := range workers {
		waitGroup.Add(1)

		go func(value int) {
			defer waitGroup.Done()

			if _, err := WriteJSON(path, map[string]int{"worker": value}, WithAtomic(true)); err != nil {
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
	require.NoError(t, json.Unmarshal(mustReadFile(t, path), &got))
	require.Contains(t, got, "worker")
	assertNoTempFiles(t, dir, "concurrent.json")
}

func TestWriteJSONMarshalFailurePreservesFile(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "keep.json", []byte(`{"keep":true}`))

			_, err := WriteJSON(path, make(chan int), WithAtomic(atomic))
			require.ErrorContains(t, err, "marshal JSON")

			require.JSONEq(t, `{"keep":true}`, string(mustReadFile(t, path)))

			var unsupported *json.UnsupportedTypeError
			require.ErrorAs(t, err, &unsupported)
		})
	}
}

func TestWriteJSONMaxFileSizePreservesFile(t *testing.T) {
	path := createFile(t, t.TempDir(), "limit.json", []byte(`{"keep":true}`))

	_, err := WriteJSON(path, map[string]string{"key": "value"}, WithMaxFileSize(4))
	require.ErrorContains(t, err, "exceeds limit")
	require.ErrorIs(t, err, ErrFileTooLarge)
	require.JSONEq(t, `{"keep":true}`, string(mustReadFile(t, path)))
}

func TestWriteJSONMatchesMarshal(t *testing.T) {
	data := map[string]any{
		"name": "gopher",
		"tags": []string{"a", "b"},
	}

	want, err := MarshalJSON(data, WithIndent(2))
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "consistent.json")
	_, err = WriteJSON(path, data, WithIndent(2))
	require.NoError(t, err)
	require.Equal(t, want, mustReadFile(t, path))
}

func TestWriteJSONIndentOptions(t *testing.T) {
	dir := t.TempDir()
	data := map[string]string{"key": "value"}

	spaces := filepath.Join(dir, "spaces.json")
	_, err := WriteJSON(spaces, data, WithIndent(2))
	require.NoError(t, err)
	spacesContent := string(mustReadFile(t, spaces))
	require.Contains(t, spacesContent, "\n  \"key\"")
	require.False(t, strings.HasSuffix(spacesContent, "\n"), "不应有尾部换行")

	tab := filepath.Join(dir, "tab.json")
	_, err = WriteJSON(tab, data, WithIndentString("\t"))
	require.NoError(t, err)
	require.Contains(t, string(mustReadFile(t, tab)), "\n\t\"key\"")
}

func TestWriteJSONEscapeHTML(t *testing.T) {
	dir := t.TempDir()
	data := map[string]string{"html": "<b>&"}

	escaped := filepath.Join(dir, "escaped.json")
	_, err := WriteJSON(escaped, data)
	require.NoError(t, err)
	require.Contains(t, string(mustReadFile(t, escaped)), `\u003cb\u003e\u0026`)

	raw := filepath.Join(dir, "raw.json")
	_, err = WriteJSON(raw, data, WithEscapeHTML(false))
	require.NoError(t, err)
	require.Contains(t, string(mustReadFile(t, raw)), "<b>&")
}

func TestWriteJSONCanceledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canceled.json")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := WriteJSON(path, map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	_, statErr := os.Stat(path)
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestReadJSONWithTimeoutSuccess(t *testing.T) {
	path := createFile(t, t.TempDir(), "timeout.json", []byte(`{"key":"value"}`))

	var got map[string]string
	_, err := ReadJSONWithTimeout(path, &got, time.Second)
	require.NoError(t, err)
	require.Equal(t, "value", got["key"])
}

func TestWriteJSONWithTimeoutSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timeout.json")

	_, err := WriteJSONWithTimeout(path, map[string]string{"key": "value"}, time.Second, WithIndent(2))
	require.NoError(t, err)
	require.Contains(t, string(mustReadFile(t, path)), "\n  \"key\"")

	zeroPath := filepath.Join(t.TempDir(), "timeout-zero.json")
	_, err = WriteJSONWithTimeout(zeroPath, map[string]string{"key": "value"}, 0)
	require.NoError(t, err)
}

func TestMarshalJSON(t *testing.T) {
	data := map[string]string{"key": "value"}

	encoded, err := MarshalJSON(data)
	require.NoError(t, err)
	require.JSONEq(t, `{"key":"value"}`, string(encoded))
	require.NotContains(t, string(encoded), "\n")

	indented, err := MarshalJSON(data, WithIndent(2))
	require.NoError(t, err)
	require.Contains(t, string(indented), "\n  \"key\"")
	require.False(t, strings.HasSuffix(string(indented), "\n"))

	tabbed, err := MarshalJSON(data, WithIndentString("\t"))
	require.NoError(t, err)
	require.Contains(t, string(tabbed), "\n\t\"key\"")
}

func TestMarshalJSONError(t *testing.T) {
	encoded, err := MarshalJSON(make(chan int))
	require.Error(t, err)
	require.Nil(t, encoded)

	var unsupported *json.UnsupportedTypeError
	require.ErrorAs(t, err, &unsupported)
}

func TestMarshalJSONContextAndTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	encoded, err := MarshalJSON(map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, encoded)

	_, err = MarshalJSON(map[string]int{"a": 1}, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestUnmarshalJSON(t *testing.T) {
	var got map[string]string

	err := UnmarshalJSON([]byte(`{"key":"value"}`), &got)
	require.NoError(t, err)
	require.Equal(t, "value", got["key"])
}

func TestUnmarshalJSONEmptyData(t *testing.T) {
	var got any

	for name, data := range map[string][]byte{
		"nil":        nil,
		"empty":      {},
		"whitespace": []byte(" \n\t"),
	} {
		t.Run(name, func(t *testing.T) {
			err := UnmarshalJSON(data, &got)
			require.ErrorIs(t, err, ErrEmptyData)
			require.ErrorContains(t, err, ErrEmptyData.Error())
		})
	}
}

func TestUnmarshalJSONInvalidData(t *testing.T) {
	var got any

	err := UnmarshalJSON([]byte(`{"key":`), &got)
	require.ErrorContains(t, err, "unmarshal JSON")

	var syntaxErr *json.SyntaxError
	require.ErrorAs(t, err, &syntaxErr)
}

func TestUnmarshalJSONReceiverValidation(t *testing.T) {
	valid := []byte(`{"key":"value"}`)
	var nilPointer *map[string]string

	cases := map[string]any{
		"nil interface":     nil,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
	}

	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			err := UnmarshalJSON(valid, target)
			require.Error(t, err)
		})
	}
}

func TestUnmarshalJSONContextAndTimeout(t *testing.T) {
	data := []byte(`{"key":"value"}`)
	var got map[string]string

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := UnmarshalJSON(data, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	err = UnmarshalJSON(data, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// slowJSONMarshaler 用于验证编码耗时超过 deadline 后是否被取消。
type slowJSONMarshaler struct {
	delay time.Duration
}

func (m slowJSONMarshaler) MarshalJSON() ([]byte, error) {
	time.Sleep(m.delay)

	return []byte(`{}`), nil
}

// slowJSONUnmarshaler 用于验证解码耗时超过 deadline 后是否被取消。
type slowJSONUnmarshaler struct {
	delay time.Duration
}

func (m *slowJSONUnmarshaler) UnmarshalJSON([]byte) error {
	time.Sleep(m.delay)

	return nil
}

func TestReadJSONPostDecodeContextCheck(t *testing.T) {
	const (
		timeout = 20 * time.Millisecond
		delay   = 80 * time.Millisecond
	)

	path := createFile(t, t.TempDir(), "slow.json", []byte(`{}`))

	target := slowJSONUnmarshaler{delay: delay}
	_, err := ReadJSON(path, &target, WithTimeout(timeout))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	target = slowJSONUnmarshaler{delay: delay}
	_, err = ReadJSONWithTimeout(path, &target, timeout)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestJSONPostCodecContextCheck(t *testing.T) {
	const (
		timeout = 20 * time.Millisecond
		delay   = 80 * time.Millisecond
	)

	encoded, err := MarshalJSON(slowJSONMarshaler{delay: delay}, WithTimeout(timeout))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, encoded)

	target := slowJSONUnmarshaler{delay: delay}
	err = UnmarshalJSON([]byte(`{}`), &target, WithTimeout(timeout))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestJSONTimeoutHelpersCombineOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "timeout.json")

	_, err := WriteJSONWithTimeout(
		path,
		map[string]string{"key": "value"},
		time.Minute,
		WithAtomic(true),
		WithIndent(2),
	)
	require.NoError(t, err)

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(content), "  \"key\": \"value\"")

	var got map[string]string
	_, err = ReadJSONWithTimeout(path, &got, time.Minute, WithMaxFileSize(1<<20))
	require.NoError(t, err)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestWriteJSONCleansLexicalPath(t *testing.T) {
	dir := t.TempDir()
	sep := string(os.PathSeparator)
	target := dir + sep + "missing" + sep + ".." + sep + "out.json"

	_, err := WriteJSON(target, map[string]int{"a": 1})
	require.NoError(t, err)

	// "missing/.." 归一化后不应留下多余目录。
	_, statErr := os.Stat(filepath.Join(dir, "missing"))
	require.ErrorIs(t, statErr, fs.ErrNotExist)

	content, err := os.ReadFile(filepath.Join(dir, "out.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1}`, string(content))
}

func TestWriteJSONAtomicCleansLexicalPath(t *testing.T) {
	dir := t.TempDir()
	sep := string(os.PathSeparator)
	target := dir + sep + "missing" + sep + ".." + sep + "out.json"

	_, err := WriteJSON(target, map[string]int{"a": 1}, WithAtomic(true))
	require.NoError(t, err)

	_, statErr := os.Stat(filepath.Join(dir, "missing"))
	require.ErrorIs(t, statErr, fs.ErrNotExist)
	assertNoTempFiles(t, dir, "out.json")
}

func TestWriteJSONLexicalPathKeepsKernelSemanticsWithSymlink(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	other := filepath.Join(dir, "other")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	require.NoError(t, os.MkdirAll(other, 0o755))

	link := filepath.Join(sub, "link")
	if err := os.Symlink(other, link); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	// 内核解析：link -> dir/other，link/.. 回到 dir，因此目标是 dir/out.json。
	// filepath.Clean 的词法结果是 dir/sub/out.json，不能采用。
	sep := string(os.PathSeparator)
	target := sub + sep + "link" + sep + ".." + sep + "out.json"

	_, err := WriteJSON(target, map[string]int{"a": 1})
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(dir, "out.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1}`, string(content))

	_, statErr := os.Stat(filepath.Join(sub, "out.json"))
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestUnmarshalJSONDeepNestingReturnsError(t *testing.T) {
	const depth = 20000

	data := strings.Repeat("[", depth) + strings.Repeat("]", depth)

	var got any

	err := UnmarshalJSON([]byte(data), &got)
	require.Error(t, err)
}
