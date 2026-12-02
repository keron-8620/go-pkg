package serializer

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestValidatePath(t *testing.T) {
	valid := []string{
		"config.json",
		"./config.json",
		"relative/dir/config.json",
		"../up.json",
		"/absolute/path.json",
		"/tmp/a/../../etc/passwd",
	}

	for _, path := range valid {
		require.NoError(t, validatePath(path), path)
	}

	invalid := []string{
		"",
		"   ",
		"\n\t",
		"\x00",
		"a\x00b",
	}

	for _, path := range invalid {
		require.Error(t, validatePath(path), path)
	}
}

func TestValidateReceiver(t *testing.T) {
	var nilPointer *int
	var nilMap map[string]string

	require.NoError(t, validateReceiver(&struct{}{}))
	require.NoError(t, validateReceiver(new(map[string]string)))

	cases := map[string]any{
		"nil interface":     nil,
		"non-pointer":       42,
		"non-pointer map":   map[string]string{},
		"typed nil pointer": nilPointer,
		"typed nil map":     nilMap,
	}

	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			require.Error(t, validateReceiver(target))
		})
	}
}

func TestCheckContext(t *testing.T) {
	var nilContext context.Context
	require.NoError(t, checkContext(nilContext))
	require.NoError(t, checkContext(context.Background()))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := checkContext(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "操作已取消")
}

func TestContextReader(t *testing.T) {
	reader := contextReader{ctx: context.Background(), reader: strings.NewReader("abc")}
	require.Equal(t, "abc", string(readAll(t, reader)))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	reader = contextReader{ctx: ctx, reader: strings.NewReader("abc")}
	_, err := reader.Read(make([]byte, 1))
	require.ErrorIs(t, err, context.Canceled)
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "data.bin", []byte("payload"))

	data, err := readFile(context.Background(), path, DefaultOptions())
	require.NoError(t, err)
	require.Equal(t, []byte("payload"), data)

	empty := createFile(t, dir, "empty.bin", nil)

	data, err = readFile(context.Background(), empty, DefaultOptions())
	require.NoError(t, err)
	require.Empty(t, data)
}

func TestReadFileErrors(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "data.bin", []byte("payload"))

	_, err := readFile(context.Background(), filepath.Join(dir, "missing.bin"), DefaultOptions())
	require.ErrorIs(t, err, fs.ErrNotExist)

	_, err = readFile(context.Background(), dir, DefaultOptions())
	require.ErrorContains(t, err, "路径是目录")

	options := DefaultOptions()
	options.MaxFileSize = 3

	_, err = readFile(context.Background(), path, options)
	require.ErrorContains(t, err, "文件大小超过限制")
}

func TestReadFileCanceledContext(t *testing.T) {
	path := createFile(t, t.TempDir(), "data.bin", []byte("payload"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := readFile(ctx, path, DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "读取文件已取消")
}

func TestResolveWriteTarget(t *testing.T) {
	dir := t.TempDir()
	regular := createFile(t, dir, "regular.json", []byte("{}"))

	target, err := resolveWriteTarget(regular)
	require.NoError(t, err)
	require.Equal(t, regular, target)

	missing := filepath.Join(dir, "missing.json")

	target, err = resolveWriteTarget(missing)
	require.NoError(t, err)
	require.Equal(t, missing, target)
}

func TestResolveWriteTargetSymlink(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	realTarget := createFile(t, dir, "target.json", []byte("{}"))
	link := filepath.Join(dir, "link.json")

	if err := os.Symlink(realTarget, link); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	target, err := resolveWriteTarget(link)
	require.NoError(t, err)
	require.Equal(t, realTarget, target)
}

func TestResolveWriteTargetDanglingSymlink(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	link := filepath.Join(dir, "dangling.json")
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing.json"), link))

	_, err := resolveWriteTarget(link)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestWriteFileDirect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "direct.bin")

	written, err := writeFileDirect(context.Background(), path, []byte("direct"), DefaultOptions())
	require.NoError(t, err)
	require.EqualValues(t, 6, written)
	require.Equal(t, "direct", string(mustReadFile(t, path)))
}

func TestWriteFileDirectCanceled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canceled.bin")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := writeFileDirect(ctx, path, []byte("data"), DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)

	_, statErr := os.Stat(path)
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "atomic.bin")

	written, err := writeFileAtomic(context.Background(), path, []byte("atomic"), DefaultOptions())
	require.NoError(t, err)
	require.EqualValues(t, 6, written)
	require.Equal(t, "atomic", string(mustReadFile(t, path)))
	assertNoTempFiles(t, dir, "atomic.bin")
}

func TestWriteFileAtomicPreservesMode(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	path := createFile(t, dir, "atomic.bin", []byte("old"))
	require.NoError(t, os.Chmod(path, 0o600))

	_, err := writeFileAtomic(context.Background(), path, []byte("new"), DefaultOptions())
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteFileAtomicCanceled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "canceled.bin")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := writeFileAtomic(ctx, path, []byte("data"), DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	assertNoTempFiles(t, dir, "canceled.bin")
}

func TestNewResult(t *testing.T) {
	start := time.Now()
	result := newResult("/tmp/a.json", 12, start, nil)
	require.NotNil(t, result)
	require.Equal(t, "/tmp/a.json", result.FilePath)
	require.EqualValues(t, 12, result.Size)
	require.True(t, result.Success)
	require.Empty(t, result.Error)
	require.GreaterOrEqual(t, result.Duration, time.Duration(0))

	result = newResult("/tmp/b.json", 0, start, errors.New("boom"))
	require.NotNil(t, result)
	require.False(t, result.Success)
	require.Equal(t, "boom", result.Error)
}

func TestBusinessErrorsAreNotSentinel(t *testing.T) {
	err := fileSizeError("/tmp/a", 1, 2)
	require.False(t, errors.Is(err, fs.ErrNotExist))
	require.ErrorContains(t, err, "最大限制=1")
	require.ErrorContains(t, err, "当前大小=2")
}

func readAll(t *testing.T, reader interface{ Read([]byte) (int, error) }) []byte {
	t.Helper()

	var buf bytes.Buffer

	chunk := make([]byte, 2)

	for {
		n, err := reader.Read(chunk)
		buf.Write(chunk[:n])

		if err != nil {
			break
		}
	}

	return buf.Bytes()
}
