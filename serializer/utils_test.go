package serializer

import (
	"bytes"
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
		err := validatePath(path)
		require.Error(t, err, path)
		require.ErrorIs(t, err, ErrInvalidPath, path)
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
			err := validateReceiver(target)
			require.Error(t, err)
			require.ErrorIs(t, err, ErrInvalidReceiver)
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
	require.ErrorContains(t, err, "operation canceled")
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

	data, size, err := readFile(context.Background(), path, DefaultOptions())
	require.NoError(t, err)
	require.Equal(t, []byte("payload"), data)
	require.Equal(t, int64(len(data)), size)

	empty := createFile(t, dir, "empty.bin", nil)

	data, size, err = readFile(context.Background(), empty, DefaultOptions())
	require.NoError(t, err)
	require.Empty(t, data)
	require.Zero(t, size)
}

func TestReadFileErrors(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "data.bin", []byte("payload"))

	missing := filepath.Join(dir, "missing.bin")
	_, size, err := readFile(context.Background(), missing, DefaultOptions())
	require.ErrorIs(t, err, fs.ErrNotExist)
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, missing, pathErr.Path)
	require.Zero(t, size)

	_, _, err = readFile(context.Background(), dir, DefaultOptions())
	require.ErrorContains(t, err, "path is a directory")
	require.ErrorIs(t, err, ErrNonRegularFile)

	options := DefaultOptions()
	options.MaxFileSize = 3

	_, size, err = readFile(context.Background(), path, options)
	require.Equal(t, int64(len("payload")), size)
	require.ErrorContains(t, err, "file size exceeds limit")
	require.ErrorIs(t, err, ErrFileTooLarge)
}

func TestReadFileCanceledContext(t *testing.T) {
	path := createFile(t, t.TempDir(), "data.bin", []byte("payload"))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err := readFile(ctx, path, DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "read file canceled")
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

func TestWriteFileDirectCancelBeforeWriteKeepsFile(t *testing.T) {
	for _, failAt := range []int{3, 4} {
		t.Run(fmt.Sprintf("failAt=%d", failAt), func(t *testing.T) {
			dir := t.TempDir()
			path := createFile(t, dir, "cancel-before-write.bin", []byte("important"))
			ctx := &countingContext{Context: context.Background(), failAt: failAt}

			written, err := writeFileDirect(ctx, path, []byte("replacement"), DefaultOptions())
			require.ErrorIs(t, err, context.Canceled)
			require.Zero(t, written)
			require.Equal(t, "important", string(mustReadFile(t, path)), "首块写入前取消不应截断原文件")
		})
	}
}

func TestWriteFileDirectCancelBeforeWriteDoesNotCreateFile(t *testing.T) {
	for _, failAt := range []int{3, 4} {
		t.Run(fmt.Sprintf("failAt=%d", failAt), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "missing.bin")
			ctx := &countingContext{Context: context.Background(), failAt: failAt}

			written, err := writeFileDirect(ctx, path, []byte("data"), DefaultOptions())
			require.ErrorIs(t, err, context.Canceled)
			require.Zero(t, written)

			_, statErr := os.Stat(path)
			require.ErrorIs(t, statErr, fs.ErrNotExist, "首块写入前取消不应创建空文件")
		})
	}
}

func TestWriteFileDirectPartialCancelTruncatesToWritten(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "partial.bin", bytes.Repeat([]byte("O"), 100000))
	ctx := &countingContext{Context: context.Background(), failAt: 5}

	written, err := writeFileDirect(ctx, path, bytes.Repeat([]byte("N"), 100000), DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	require.EqualValues(t, 32768, written)

	got := mustReadFile(t, path)
	require.Len(t, got, 32768, "失败后应截断到实际写入长度，不能残留旧尾部")
	require.Equal(t, bytes.Repeat([]byte("N"), 32768), got)
}

func TestWriteFileDirectMkdirFailure(t *testing.T) {
	dir := t.TempDir()
	parent := createFile(t, dir, "parent.bin", []byte("x"))
	target := filepath.Join(parent, "child.bin")

	_, err := writeFileDirect(context.Background(), target, []byte("data"), DefaultOptions())
	require.ErrorContains(t, err, "create parent directory")
}

func TestWriteJSONTrailingSeparatorDoesNotCreateParent(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "nested", "sub") + string(os.PathSeparator)

			_, err := WriteJSON(target, map[string]int{"a": 1}, WithAtomic(atomic))
			require.ErrorIs(t, err, ErrInvalidPath)
			require.ErrorContains(t, err, "ends with a separator")

			_, statErr := os.Stat(filepath.Join(dir, "nested"))
			require.True(t, os.IsNotExist(statErr), "失败写入不应创建父目录")
		})
	}
}

func TestWriteJSONExistingDirectoryTrailingSeparator(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	require.NoError(t, os.Mkdir(existing, 0o755))

	_, err := WriteJSON(existing+string(os.PathSeparator), map[string]int{"a": 1})
	require.ErrorIs(t, err, ErrNonRegularFile)
}

func TestWriteFileDirectOpenFailure(t *testing.T) {
	skipOnWindows(t)
	if os.Geteuid() == 0 {
		t.Skip("root 可绕过目录权限")
	}

	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	target := filepath.Join(dir, "denied.bin")

	_, err := writeFileDirect(context.Background(), target, []byte("data"), DefaultOptions())
	require.ErrorContains(t, err, "open file")
}

func TestWriteTempFileCreateFailure(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	_, err := writeTempFile(context.Background(), missing, "x.bin", []byte("data"), 0o600)
	require.ErrorContains(t, err, "create temp file")
}

func TestWriteTempFileCanceled(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := writeTempFile(ctx, dir, "x.bin", []byte("data"), 0o600)
	require.ErrorIs(t, err, context.Canceled)
	assertNoTempFiles(t, dir, "x.bin")
}

func TestOpenWriteFileExclusive(t *testing.T) {
	dir := t.TempDir()
	existing := createFile(t, dir, "exclusive.bin", []byte("old"))

	file, err := openWriteFile(existing, 0o600, true, true)
	if file != nil {
		_ = file.Close()
	}
	require.ErrorIs(t, err, fs.ErrExist, "O_EXCL 对已存在文件应返回 fs.ErrExist")

	file, err = openWriteFile(existing, 0o600, false, false)
	require.NoError(t, err)
	require.NoError(t, file.Close())

	missing := filepath.Join(dir, "created.bin")
	file, err = openWriteFile(missing, 0o600, true, true)
	require.NoError(t, err)
	require.NoError(t, file.Close())

	info, err := os.Stat(missing)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteFileDirectTruncatesOldContent(t *testing.T) {
	dir := t.TempDir()
	path := createFile(t, dir, "shorten.bin", []byte("longer old content"))

	written, err := writeFileDirect(context.Background(), path, []byte("new"), DefaultOptions())
	require.NoError(t, err)
	require.EqualValues(t, 3, written)
	require.Equal(t, "new", string(mustReadFile(t, path)))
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

// 内容被整体替换后，setuid/setgid/sticky 不应静默延续到新 inode：
// 与 fileutils.CopyFile 的“仅保留普通权限位”语义保持一致。
func TestWriteFileAtomicDropsSpecialMode(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	path := createFile(t, dir, "atomic-special.bin", []byte("old"))
	require.NoError(t, os.Chmod(path, 0o600|os.ModeSetuid))

	_, err := writeFileAtomic(context.Background(), path, []byte("new"), DefaultOptions())
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.Zero(t, info.Mode()&os.ModeSetuid, "原子写不应保留 setuid 位")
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

func TestBusinessErrorsAreNotSentinel(t *testing.T) {
	err := fileSizeError("/tmp/a", 1, 2)
	require.False(t, errors.Is(err, fs.ErrNotExist))
	require.ErrorContains(t, err, "limit=1")
	require.ErrorContains(t, err, "actual=2")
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

// cancelAfterFirstWrite 在第一次写入后触发取消，用于验证分块写入的上下文检查。
type cancelAfterFirstWrite struct {
	cancel context.CancelFunc
	writes int
	bytes  int
}

func (w *cancelAfterFirstWrite) Write(p []byte) (int, error) {
	w.writes++
	w.bytes += len(p)
	if w.writes == 1 {
		w.cancel()
	}

	return len(p), nil
}

// countingContext 在 Err 被调用到指定次数后返回取消，用于验证写入后的复查。
type countingContext struct {
	context.Context
	calls  int
	failAt int
}

func (c *countingContext) Err() error {
	c.calls++
	if c.calls >= c.failAt {
		return context.Canceled
	}

	return nil
}

// replacingContext 在 Err 被调用到指定次数时，把 replacement 重命名到
// target，再返回取消，用于验证清理逻辑不会误删替换上来的文件。
type replacingContext struct {
	context.Context
	calls       int
	failAt      int
	target      string
	replacement string
	once        sync.Once
}

func (c *replacingContext) Err() error {
	c.calls++
	if c.calls < c.failAt {
		return nil
	}
	c.once.Do(func() {
		_ = os.Rename(c.replacement, c.target)
	})

	return context.Canceled
}

func TestWriteFileDirectCleanupDoesNotRemoveReplacedFile(t *testing.T) {
	skipOnWindows(t)

	dir := t.TempDir()
	target := filepath.Join(dir, "target.bin")
	replacement := createFile(t, dir, "replacement.bin", nil)
	ctx := &replacingContext{
		Context:     context.Background(),
		failAt:      3,
		target:      target,
		replacement: replacement,
	}

	written, err := writeFileDirect(ctx, target, []byte("data"), DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, written)

	// 路径在 Stat 与 Remove 之间被替换为空文件时，清理不能删除它。
	info, statErr := os.Stat(target)
	require.NoError(t, statErr)
	require.Zero(t, info.Size())
}

func TestWriteFileDirectChecksContextAfterWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "post-write.bin")
	ctx := &countingContext{Context: context.Background(), failAt: 5}

	written, err := writeFileDirect(ctx, path, []byte("data"), DefaultOptions())
	require.ErrorIs(t, err, context.Canceled)
	require.EqualValues(t, 4, written)
	require.Equal(t, "data", string(mustReadFile(t, path)))
}

func TestWriteAllChecksContextBetweenChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	writer := &cancelAfterFirstWrite{cancel: cancel}
	data := bytes.Repeat([]byte("x"), 3*32*1024)

	written, err := writeAll(ctx, writer, data)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, int64(32*1024), written)
	require.Equal(t, 1, writer.writes)
}

func TestValidationErrorsDoNotRepeatSentinelText(t *testing.T) {
	err := validatePath("")
	require.ErrorIs(t, err, ErrInvalidPath)
	require.NotContains(t, err.Error(), ErrInvalidPath.Error())

	err = validatePath("a\x00b")
	require.ErrorIs(t, err, ErrInvalidPath)
	require.NotContains(t, err.Error(), ErrInvalidPath.Error())

	var nilPointer *int
	err = validateReceiver(nilPointer)
	require.ErrorIs(t, err, ErrInvalidReceiver)
	require.NotContains(t, err.Error(), ErrInvalidReceiver.Error())

	err = validateReceiver(42)
	require.ErrorIs(t, err, ErrInvalidReceiver)
	require.NotContains(t, err.Error(), ErrInvalidReceiver.Error())
}

func TestCheckContextDistinguishesDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	err := checkContext(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Contains(t, err.Error(), "operation timed out")

	ctx, cancel = context.WithCancel(context.Background())
	cancel()

	err = checkContext(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Contains(t, err.Error(), "operation canceled")
}

func TestCleanCreateTarget(t *testing.T) {
	dir := t.TempDir()
	sep := string(os.PathSeparator)

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))

	// 普通 ".."：词法归一化与内核解析一致。
	require.Equal(t,
		filepath.Join(dir, "out.json"),
		cleanCreateTarget(dir+sep+"sub"+sep+".."+sep+"out.json"))

	// "missing" 不存在：允许归一到清理后的路径，避免创建 missing 目录。
	require.Equal(t,
		filepath.Join(dir, "out.json"),
		cleanCreateTarget(dir+sep+"missing"+sep+".."+sep+"out.json"))

	// ".." 之前是符号链接：保留原路径。
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(filepath.Join(dir, "sub"), link))

	raw := dir + sep + "link" + sep + ".." + sep + "out.json"
	require.True(t, dotDotCrossesSymlink(raw))
	require.Equal(t, raw, cleanCreateTarget(raw))
}
