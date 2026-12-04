package serializer

import (
	"context"
	"errors"
	"fmt"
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
	size, err := ReadYAML(path, &got)
	require.NoError(t, err)
	require.Equal(t, int64(len(content)), size)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestReadYAMLAnchors(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "anchors.yaml", []byte("base: &b\n  x: 1\ncopy: *b\n"))

	var got map[string]map[string]int
	_, err := ReadYAML(path, &got)
	require.NoError(t, err)
	require.Equal(t, 1, got["base"]["x"])
	require.Equal(t, 1, got["copy"]["x"])
}

func TestReadYAMLMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yaml")

	var got any
	_, err := ReadYAML(path, &got)
	require.Error(t, err)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestReadYAMLEmptyAndWhitespace(t *testing.T) {
	cases := map[string][]byte{
		"empty":         {},
		"whitespace":    []byte(" \n\t"),
		"comment only":  []byte("# only comment\n"),
		"document mark": []byte("---\n"),
		"document end":  []byte("...\n"),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "empty.yaml", content)

			var got any
			_, err := ReadYAML(path, &got)
			require.ErrorIs(t, err, ErrEmptyFile)
		})
	}
}

func TestReadYAMLMultipleDocuments(t *testing.T) {
	cases := map[string][]byte{
		"two documents": []byte("a: 1\n---\nb: 2\n"),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "multi.yaml", content)

			got := map[string]int{"stale": 1}
			_, err := ReadYAML(path, &got)
			require.ErrorIs(t, err, ErrMultipleDocuments)
			require.Equal(t, map[string]int{"stale": 1}, got, "多文档不应部分解码")
		})
	}
}

func TestReadYAMLSingleDocumentWithMarker(t *testing.T) {
	cases := map[string][]byte{
		"marker":             []byte("---\nkey: value\n"),
		"directive":          []byte("%YAML 1.2\n---\nkey: value\n"),
		"trailing separator": []byte("key: value\n---\n"),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := createFile(t, t.TempDir(), "single.yaml", content)

			var got map[string]string
			_, err := ReadYAML(path, &got)
			require.NoError(t, err)
			require.Equal(t, "value", got["key"])
		})
	}
}

func TestReadYAMLInvalidContent(t *testing.T) {
	path := createFile(t, t.TempDir(), "invalid.yaml", []byte("key: [\n"))

	var got any
	_, err := ReadYAML(path, &got)
	require.ErrorContains(t, err, "parse YAML")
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
			_, err := ReadYAML(path, target)
			require.Error(t, err)
		})
	}
}

func TestReadYAMLContextAndTimeout(t *testing.T) {
	path := createFile(t, t.TempDir(), "context.yaml", []byte("key: value\n"))

	var got any
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := ReadYAML(path, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	_, err = ReadYAML(path, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = ReadYAMLWithTimeout(path, &got, 0)
	require.NoError(t, err)

	_, err = ReadYAMLWithTimeout(path, &got, -time.Second)
	require.NoError(t, err)
}

func TestReadYAMLNullIntoMap(t *testing.T) {
	path := createFile(t, t.TempDir(), "null.yaml", []byte("null\n"))

	got := map[string]string{"stale": "value"}
	_, err := ReadYAML(path, &got)
	// goccy/go-yaml 把 null 解码到 mapping 目标时返回错误；JSON 则成功。
	require.Error(t, err)
}

func TestReadYAMLMaxFileSize(t *testing.T) {
	content := []byte("key: value\n")
	path := createFile(t, t.TempDir(), "large.yaml", content)

	var got any
	size, err := ReadYAML(path, &got, WithMaxFileSize(4))
	require.ErrorContains(t, err, "exceeds limit")
	require.Equal(t, int64(len(content)), size, "错误路径也应保留已获知的大小")
}

// slowYAMLUnmarshaler 用于验证 YAML 解码耗时超过 deadline 后是否被取消。
type slowYAMLUnmarshaler struct {
	delay time.Duration
}

func (m *slowYAMLUnmarshaler) UnmarshalYAML([]byte) error {
	time.Sleep(m.delay)

	return nil
}

func TestReadYAMLPostDecodeContextCheck(t *testing.T) {
	const (
		timeout = 20 * time.Millisecond
		delay   = 80 * time.Millisecond
	)

	path := createFile(t, t.TempDir(), "slow.yaml", []byte("key: value\n"))

	target := slowYAMLUnmarshaler{delay: delay}
	_, err := ReadYAML(path, &target, WithTimeout(timeout))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	target = slowYAMLUnmarshaler{delay: delay}
	_, err = ReadYAMLWithTimeout(path, &target, timeout)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestReadYAMLWithTimeoutSuccess(t *testing.T) {
	path := createFile(t, t.TempDir(), "timeout.yaml", []byte("key: value\n"))

	var got map[string]string
	_, err := ReadYAMLWithTimeout(path, &got, time.Second)
	require.NoError(t, err)
	require.Equal(t, "value", got["key"])
}

func TestWriteYAMLSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")

	size, err := WriteYAML(path, map[string]string{"key": "value"})
	require.NoError(t, err)

	content := mustReadFile(t, path)
	require.Equal(t, "key: value\n", string(content))
	require.Equal(t, int64(len(content)), size)
}

func TestWriteYAMLAtomicAndDirect(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")

			_, err := WriteYAML(path, map[string]int{"value": 1}, WithAtomic(atomic))
			require.NoError(t, err)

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

	_, err := WriteYAML(path, map[string]string{"key": "value"}, WithMaxFileSize(4))
	require.ErrorContains(t, err, "exceeds limit")
	require.ErrorIs(t, err, ErrFileTooLarge)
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

			_, err := WriteYAML(path, make(chan int), WithAtomic(atomic))
			require.ErrorContains(t, err, "marshal YAML")

			require.Equal(t, "keep: true\n", string(mustReadFile(t, path)))
		})
	}
}

func TestWriteYAMLCanceledContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canceled.yaml")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := WriteYAML(path, map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	_, statErr := os.Stat(path)
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestWriteYAMLWithTimeoutSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timeout.yaml")

	_, err := WriteYAMLWithTimeout(path, map[string]string{"key": "value"}, time.Second)
	require.NoError(t, err)
	require.True(t, strings.Contains(string(mustReadFile(t, path)), "key: value"))

	zeroPath := filepath.Join(t.TempDir(), "timeout-zero.yaml")
	_, err = WriteYAMLWithTimeout(zeroPath, map[string]string{"key": "value"}, 0)
	require.NoError(t, err)
}

func TestWriteYAMLRejectsInvalidPath(t *testing.T) {
	dir := t.TempDir()

	for name, path := range map[string]string{
		"empty": "",
		"blank": "   ",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := WriteYAML(path, map[string]int{"a": 1})
			require.Error(t, err)
		})
	}

	_, err := WriteYAML(filepath.Join(dir, "bad\x00name.yaml"), map[string]int{"a": 1})
	require.Error(t, err)
}

func TestMarshalYAML(t *testing.T) {
	encoded, err := MarshalYAML(map[string]string{"key": "value"})
	require.NoError(t, err)
	require.Equal(t, "key: value\n", string(encoded))
}

func TestMarshalYAMLError(t *testing.T) {
	encoded, err := MarshalYAML(make(chan int))
	require.ErrorContains(t, err, "marshal YAML")
	require.Nil(t, encoded)
}

func TestMarshalYAMLContextAndTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	encoded, err := MarshalYAML(map[string]int{"a": 1}, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, encoded)

	_, err = MarshalYAML(map[string]int{"a": 1}, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestUnmarshalYAML(t *testing.T) {
	var got map[string]string

	err := UnmarshalYAML([]byte("key: value\n"), &got)
	require.NoError(t, err)
	require.Equal(t, "value", got["key"])
}

func TestUnmarshalYAMLEmptyData(t *testing.T) {
	for name, data := range map[string][]byte{
		"nil":           nil,
		"empty":         {},
		"whitespace":    []byte(" \n\t"),
		"comment only":  []byte("# only comment\n"),
		"document mark": []byte("---\n"),
		"document end":  []byte("...\n"),
	} {
		t.Run(name, func(t *testing.T) {
			var got any

			err := UnmarshalYAML(data, &got)
			require.ErrorIs(t, err, ErrEmptyData)
		})
	}
}

func TestUnmarshalYAMLMultipleDocuments(t *testing.T) {
	got := map[string]int{"stale": 1}

	err := UnmarshalYAML([]byte("a: 1\n---\nb: 2\n"), &got)
	require.ErrorIs(t, err, ErrMultipleDocuments)
	require.Equal(t, map[string]int{"stale": 1}, got, "多文档不应部分解码")
}

func TestUnmarshalYAMLInvalidData(t *testing.T) {
	var got any

	err := UnmarshalYAML([]byte("key: [\n"), &got)
	require.ErrorContains(t, err, "unmarshal YAML")
}

func TestUnmarshalYAMLReceiverValidation(t *testing.T) {
	var nilPointer *map[string]string

	for name, target := range map[string]any{
		"nil interface":     nil,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
	} {
		t.Run(name, func(t *testing.T) {
			err := UnmarshalYAML([]byte("key: value\n"), target)
			require.Error(t, err)
		})
	}
}

func TestUnmarshalYAMLContextAndTimeout(t *testing.T) {
	data := []byte("key: value\n")
	var got map[string]string

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := UnmarshalYAML(data, &got, WithContext(ctx))
	require.ErrorIs(t, err, context.Canceled)

	err = UnmarshalYAML(data, &got, WithTimeout(time.Nanosecond))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func readYAMLFile(t *testing.T, path string, v any) error {
	t.Helper()

	_, err := ReadYAML(path, v)

	return err
}

func TestUnmarshalYAMLEmptyDocumentsBeforeData(t *testing.T) {
	tests := map[string][]byte{
		"comment-only first document":         []byte("---\n# only comment\n---\nkey: value\n"),
		"empty first document":                []byte("---\n---\nkey: value\n"),
		"multiple empty documents":            []byte("---\n# c\n---\n---\nkey: value\n"),
		"empty document then trailing header": []byte("---\n---\nkey: value\n---\n# tail\n"),
		"comment prefix before separators":    []byte("# c\n---\n---\nkey: value\n"),
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			var got map[string]string

			err := UnmarshalYAML(data, &got)
			require.NoError(t, err)
			require.Equal(t, map[string]string{"key": "value"}, got)
		})
	}
}

func TestReadYAMLEmptyDocumentBeforeData(t *testing.T) {
	content := []byte("---\n# only comment\n---\nkey: value\n")
	path := createFile(t, t.TempDir(), "empty-doc.yaml", content)

	var got map[string]string
	size, err := ReadYAML(path, &got)
	require.NoError(t, err)
	require.Equal(t, int64(len(content)), size)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestUnmarshalYAMLEmptyDocumentBetweenData(t *testing.T) {
	got := map[string]int{"stale": 1}

	err := UnmarshalYAML([]byte("a: 1\n---\n# c\n---\nb: 2\n"), &got)
	require.ErrorIs(t, err, ErrMultipleDocuments)
	require.Equal(t, map[string]int{"stale": 1}, got, "多文档错误时不应部分解码")
}

func TestUnmarshalYAMLInvalidDocumentAfterEmptyDocument(t *testing.T) {
	var got any

	err := UnmarshalYAML([]byte("---\n# c\n---\nkey: [\n"), &got)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrEmptyData)
}

func TestMarshalYAMLIndent(t *testing.T) {
	encoded, err := MarshalYAML(
		map[string]any{"outer": map[string]int{"inner": 1}},
		WithIndent(4),
	)
	require.NoError(t, err)
	require.Contains(t, string(encoded), "outer:\n    inner: 1\n")
}

func TestMarshalYAMLUnsupportedIndent(t *testing.T) {
	_, err := MarshalYAML(map[string]int{"a": 1}, WithIndentString("\t"))
	require.ErrorIs(t, err, ErrUnsupportedIndent)
	require.NotContains(t, err.Error(), ErrUnsupportedIndent.Error())
}

func TestWriteYAMLIndent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "indented.yaml")

	_, err := WriteYAML(path, map[string]any{"outer": map[string]int{"inner": 1}}, WithIndent(4))
	require.NoError(t, err)

	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(content), "outer:\n    inner: 1\n")
}

func TestUnmarshalYAMLAliasExpansionLimit(t *testing.T) {
	data := []byte("base: &b [1, 2, 3]\ncopy: *b\n")

	var got map[string]any
	err := UnmarshalYAML(data, &got, WithMaxYAMLExpansion(2))
	require.ErrorIs(t, err, ErrYAMLExpansionTooLarge)

	got = nil
	err = UnmarshalYAML(data, &got)
	require.NoError(t, err)
	require.Equal(t, []any{uint64(1), uint64(2), uint64(3)}, got["copy"])
}

func TestUnmarshalYAMLAliasBombRejected(t *testing.T) {
	var bomb strings.Builder
	bomb.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x]\n")
	for level := 1; level <= 7; level++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [", level, level)
		for i := 0; i < 9; i++ {
			if i > 0 {
				bomb.WriteString(", ")
			}
			fmt.Fprintf(&bomb, "*a%d", level-1)
		}
		bomb.WriteString("]\n")
	}

	var got any
	err := UnmarshalYAML([]byte(bomb.String()), &got)
	require.ErrorIs(t, err, ErrYAMLExpansionTooLarge)
}

func TestUnmarshalYAMLAliasUsesNearestPrecedingAnchor(t *testing.T) {
	// 别名只绑定它之前最近的同名锚点；锚点值内部的别名绑定在定义时确定，
	// 不随后面的重定义改变。
	data := []byte(
		"x: &x [1, 2]\n" +
			"holder: &h [*x]\n" +
			"again: &x [3]\n" +
			"copy: *h\n" +
			"after: *x\n",
	)

	var got map[string]any
	err := UnmarshalYAML(data, &got)
	require.NoError(t, err)
	require.Equal(t, []any{uint64(1), uint64(2)}, got["x"])
	require.Equal(t, []any{[]any{uint64(1), uint64(2)}}, got["holder"])
	require.Equal(t, []any{uint64(3)}, got["again"])
	require.Equal(t, []any{[]any{uint64(1), uint64(2)}}, got["copy"])
	require.Equal(t, []any{uint64(3)}, got["after"])
}

func TestUnmarshalYAMLAliasRedefinitionBombRejected(t *testing.T) {
	// 大锚点被大量别名引用后，末尾再用同名锚点定义一个极小值。旧实现按
	// 最后一个定义计价，会让这里约 110 万节点的逻辑展开绕过默认上限。
	var bomb strings.Builder
	bomb.WriteString("base: &b [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]\n")
	bomb.WriteString("big: &x [")
	for i := 0; i < 100; i++ {
		if i > 0 {
			bomb.WriteString(", ")
		}
		bomb.WriteString("*b")
	}
	bomb.WriteString("]\n")
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&bomb, "u%d: *x\n", i)
	}
	bomb.WriteString("last: &x [0]\n")

	var got map[string]any
	err := UnmarshalYAML([]byte(bomb.String()), &got)
	require.ErrorIs(t, err, ErrYAMLExpansionTooLarge)
}

func TestWrapYAMLSegmentErrorNonSyntax(t *testing.T) {
	baseErr := errors.New("boom")
	require.ErrorIs(t, wrapYAMLSegmentError(baseErr, 1), baseErr)

	wrapped := wrapYAMLSegmentError(baseErr, 3)
	require.ErrorIs(t, wrapped, baseErr)
	require.ErrorContains(t, wrapped, "YAML segment start line=3")
}

func TestYAMLTimeoutHelpersCombineOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "timeout.yaml")

	_, err := WriteYAMLWithTimeout(
		path,
		map[string]any{"outer": map[string]int{"inner": 1}},
		time.Minute,
		WithAtomic(true),
		WithIndent(4),
	)
	require.NoError(t, err)

	var got map[string]any
	_, err = ReadYAMLWithTimeout(path, &got, time.Minute, WithMaxFileSize(1<<20))
	require.NoError(t, err)
	require.Equal(t, uint64(1), got["outer"].(map[string]any)["inner"])
}

func TestUnmarshalYAMLBlockScalarWithDocumentMarker(t *testing.T) {
	var got map[string]string

	err := UnmarshalYAML([]byte("text: |\n  ---\n  hello\n"), &got)
	require.NoError(t, err)
	require.Equal(t, "---\nhello\n", got["text"])
}

func TestUnmarshalYAMLDirectiveStreamMultipleDocuments(t *testing.T) {
	tests := map[string]string{
		"yaml directive": "---\na: 1\n...\n%YAML 1.2\n---\nb: 2\n",
		"tag directive":  "---\na: 1\n...\n%TAG !e! tag:example.com,2000:\n---\nb: 2\n",
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			var got map[string]int

			err := UnmarshalYAML([]byte(data), &got)
			require.ErrorIs(t, err, ErrMultipleDocuments)
		})
	}
}

func TestUnmarshalYAMLSingleDocumentWithDirective(t *testing.T) {
	var got map[string]string

	err := UnmarshalYAML([]byte("%YAML 1.2\n---\nkey: value\n"), &got)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"key": "value"}, got)
}

func TestUnmarshalYAMLSyntaxErrorUsesOriginalLine(t *testing.T) {
	var got map[string]any

	err := UnmarshalYAML([]byte("a: 1\n---\nkey: [\n"), &got)
	require.Error(t, err)
	require.ErrorContains(t, err, "line 3")
	require.NotContains(t, err.Error(), "[2:6]")
}

func TestUnmarshalYAMLValidatesReceiverBeforeParsing(t *testing.T) {
	// 与 UnmarshalJSON 一致：接收者无效时不应先解析 YAML，更不应让语法
	// 错误掩盖 ErrInvalidReceiver。
	err := UnmarshalYAML([]byte("key: ["), 42)
	require.ErrorIs(t, err, ErrInvalidReceiver)

	// 空输入仍然优先返回 ErrEmptyData，保持与 JSON 路径相同。
	err = UnmarshalYAML(nil, 42)
	require.ErrorIs(t, err, ErrEmptyData)
}

func TestUnmarshalYAMLDirectiveAfterDataIsSyntaxError(t *testing.T) {
	var got map[string]any

	// 第二文档已写入数据后又出现 %YAML；指令前有数据，不能把它前移成
	// 第三文档的起点，否则语法错误会被误判为 ErrMultipleDocuments。
	err := UnmarshalYAML(
		[]byte("a: 1\n---\nb: 2\n%YAML 1.2\n---\nc: 3\n"),
		&got,
	)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrMultipleDocuments)
	require.ErrorContains(t, err, "line 4")
}

func TestUnmarshalYAMLEmptyRootBlockScalar(t *testing.T) {
	// "|\n---\n" 是空的根级块标量文档加一个空文档；空块标量本身合法，
	// goccy 直连会报错，本包按 PyYAML 语义解码为空字符串。
	var got string

	err := UnmarshalYAML([]byte("|\n---\n"), &got)
	require.NoError(t, err)
	require.Equal(t, "", got)
}

func TestUnmarshalYAMLManyEmptyDocuments(t *testing.T) {
	data := []byte(strings.Repeat("---\n", 5000))

	var got any
	err := UnmarshalYAML(data, &got)
	require.ErrorIs(t, err, ErrEmptyData)
}

func TestUnmarshalYAMLAliasExpansionBytesLimit(t *testing.T) {
	payload := strings.Repeat("x", 1024)
	data := []byte("base: &b " + payload + "\ncopy1: *b\ncopy2: *b\n")

	var got map[string]string
	err := UnmarshalYAML(data, &got, WithMaxYAMLExpansionBytes(1500))
	require.ErrorIs(t, err, ErrYAMLExpansionTooLarge)
	require.ErrorContains(t, err, "expansion bytes exceeded")

	got = nil
	err = UnmarshalYAML(data, &got)
	require.NoError(t, err)
	require.Equal(t, payload, got["copy1"])
	require.Equal(t, payload, got["copy2"])
}

func TestUnmarshalYAMLBytesLimitIgnoresDocumentsWithoutAliases(t *testing.T) {
	data := []byte("big: " + strings.Repeat("x", 2048) + "\n")

	var got map[string]string
	err := UnmarshalYAML(data, &got, WithMaxYAMLExpansionBytes(10))
	require.NoError(t, err)
	require.Len(t, got["big"], 2048)
}

func TestUnmarshalYAMLAliasByteBudgetInSequenceAndMergeKey(t *testing.T) {
	tests := map[string]string{
		"sequence alias": "- &a [xxxxxxxxxx, yyyyyyyyyy]\n- *a\n",
		"merge key alias": "base: &b {a: xxxxxxxxxx, b: yyyyyyyyyy}\n" +
			"child:\n  <<: *b\n  c: 3\n",
	}

	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			var got any

			err := UnmarshalYAML([]byte(data), &got, WithMaxYAMLExpansionBytes(5))
			require.ErrorIs(t, err, ErrYAMLExpansionTooLarge)
		})
	}
}

func TestUnmarshalYAMLDeepNestingReturnsError(t *testing.T) {
	const depth = 20000

	data := strings.Repeat("[", depth) + strings.Repeat("]", depth)

	var got any

	err := UnmarshalYAML([]byte(data), &got)
	require.Error(t, err)
}
