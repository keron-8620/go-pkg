package serializer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDefaultOptions(t *testing.T) {
	options := DefaultOptions()

	require.Equal(t, os.FileMode(0o644), options.FileMode)
	require.Equal(t, os.FileMode(0o755), options.DirMode)
	require.Equal(t, 0, options.Indent)
	require.Empty(t, options.IndentString)
	require.False(t, options.Atomic)
	require.EqualValues(t, 0, options.MaxFileSize)
	require.Equal(t, time.Duration(0), options.Timeout)
	require.True(t, options.EscapeHTML)
	require.Equal(t, defaultMaxYAMLExpansion, options.MaxYAMLExpansion)
	require.Equal(t, defaultMaxYAMLExpansionBytes, options.MaxYAMLExpansionBytes)
	require.NotNil(t, options.Context)
}

func TestDefaultOptionsReturnsCopy(t *testing.T) {
	first := DefaultOptions()
	first.FileMode = 0o600
	first.Atomic = true

	second := DefaultOptions()
	require.Equal(t, os.FileMode(0o644), second.FileMode)
	require.False(t, second.Atomic)
}

func TestApplyOptionsNilAndOrder(t *testing.T) {
	options := applyOptions(nil, WithIndent(4), WithIndentString("\t"), nil)
	require.Equal(t, "\t", options.indentString())
	require.Equal(t, 0, options.Indent)
	require.False(t, options.Atomic)

	options = applyOptions(WithIndentString("\t"), WithIndent(4))
	require.Equal(t, "    ", options.indentString())
	require.Empty(t, options.IndentString)
	require.Equal(t, 4, options.Indent)
}

func TestOptionValidation(t *testing.T) {
	var nilContext context.Context

	options := applyOptions(
		WithIndent(-1),
		WithMaxFileSize(-1),
		WithTimeout(-time.Second),
		WithFileMode(0),
		WithDirMode(0),
		WithContext(nilContext),
	)
	require.Equal(t, 0, options.Indent)
	require.EqualValues(t, 0, options.MaxFileSize)
	require.Equal(t, time.Duration(0), options.Timeout)
	require.Equal(t, os.FileMode(0o644), options.FileMode)
	require.Equal(t, os.FileMode(0o755), options.DirMode)
	require.NotNil(t, options.Context)

	options = applyOptions(
		WithAtomic(true),
		WithEscapeHTML(false),
		WithFileMode(0o600),
		WithDirMode(0o700),
		WithMaxFileSize(10),
		WithTimeout(time.Second),
	)
	require.True(t, options.Atomic)
	require.False(t, options.EscapeHTML)
	require.Equal(t, os.FileMode(0o600), options.FileMode)
	require.Equal(t, os.FileMode(0o700), options.DirMode)
	require.EqualValues(t, 10, options.MaxFileSize)
	require.Equal(t, time.Second, options.Timeout)
}

func TestSerializerOptionsIndentString(t *testing.T) {
	require.Empty(t, SerializerOptions{}.indentString())
	require.Empty(t, SerializerOptions{Indent: -2}.indentString())
	require.Equal(t, "  ", SerializerOptions{Indent: 2}.indentString())
	require.Equal(t, "\t", SerializerOptions{IndentString: "\t"}.indentString())
	require.Equal(t, "\t", SerializerOptions{Indent: 2, IndentString: "\t"}.indentString())
}

type testContextKey struct{}

func TestSerializerOptionsWithContext(t *testing.T) {
	ctx := context.WithValue(context.Background(), testContextKey{}, "value")

	derived, cancel := (SerializerOptions{Context: ctx}).withContext()
	require.Same(t, ctx, derived)
	cancel()

	derived, cancel = (SerializerOptions{Context: nil}).withContext()
	require.NoError(t, derived.Err())
	_, hasDeadline := derived.Deadline()
	require.False(t, hasDeadline)
	cancel()

	derived, cancel = (SerializerOptions{Context: ctx, Timeout: time.Second}).withContext()
	defer cancel()

	deadline, hasDeadline := derived.Deadline()
	require.True(t, hasDeadline)
	require.WithinDuration(t, time.Now().Add(time.Second), deadline, 2*time.Second)
	require.NoError(t, derived.Err())
}

func TestWithOptions(t *testing.T) {
	base := DefaultOptions()
	base.FileMode = 0o600
	base.Atomic = true
	base.Indent = 3
	base.EscapeHTML = false
	base.MaxFileSize = 1 << 20

	options := applyOptions(WithOptions(base))
	require.Equal(t, os.FileMode(0o600), options.FileMode)
	require.True(t, options.Atomic)
	require.Equal(t, 3, options.Indent)
	require.False(t, options.EscapeHTML)
	require.EqualValues(t, 1<<20, options.MaxFileSize)

	options = applyOptions(WithOptions(base), WithIndent(0), WithMaxFileSize(0))
	require.Equal(t, 0, options.Indent)
	require.EqualValues(t, 0, options.MaxFileSize)
	require.True(t, options.Atomic)
}

func TestWriteJSONWithOptions(t *testing.T) {
	skipOnWindows(t)

	path := filepath.Join(t.TempDir(), "with-options.json")
	options := DefaultOptions()
	options.FileMode = 0o600
	options.Atomic = true
	options.Indent = 2

	_, err := WriteJSON(path, map[string]int{"a": 1}, WithOptions(options))
	require.NoError(t, err)
	require.Contains(t, string(mustReadFile(t, path)), "\n  \"a\"")

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWithOptionsNormalizesZeroValues(t *testing.T) {
	options := applyOptions(WithOptions(SerializerOptions{}))
	require.Equal(t, os.FileMode(0o644), options.FileMode)
	require.Equal(t, os.FileMode(0o755), options.DirMode)
	require.NotNil(t, options.Context)
	require.False(t, options.Atomic)
	require.False(t, options.EscapeHTML)

	path := filepath.Join(t.TempDir(), "nested", "zero.json")
	_, err := WriteJSON(path, map[string]int{"a": 1}, WithOptions(SerializerOptions{Atomic: true}))
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	}
}

func TestWriteJSONWithNilOption(t *testing.T) {
	path := t.TempDir() + "/nil-option.json"

	_, err := WriteJSON(path, map[string]int{"a": 1}, nil, WithAtomic(true), nil)
	require.NoError(t, err)
}

func TestApplyOptionsNormalizesNegativeValues(t *testing.T) {
	options := applyOptions(WithOptions(SerializerOptions{
		Indent:                -1,
		MaxFileSize:           -1,
		Timeout:               -time.Second,
		MaxYAMLExpansion:      -1,
		MaxYAMLExpansionBytes: -1,
	}))

	require.Zero(t, options.Indent)
	require.Zero(t, options.MaxFileSize)
	require.Zero(t, options.Timeout)
	require.Equal(t, defaultMaxYAMLExpansion, options.MaxYAMLExpansion)
	require.Equal(t, defaultMaxYAMLExpansionBytes, options.MaxYAMLExpansionBytes)
	require.NotNil(t, options.Context, "WithOptions 后 Context 也应归一化")
}

func TestWithMaxYAMLExpansionValidation(t *testing.T) {
	options := applyOptions(WithMaxYAMLExpansion(-1))
	require.Equal(t, defaultMaxYAMLExpansion, options.MaxYAMLExpansion)

	options = applyOptions(WithMaxYAMLExpansion(42))
	require.Equal(t, 42, options.MaxYAMLExpansion)

	options = applyOptions(WithMaxYAMLExpansion(42), WithOptions(SerializerOptions{}))
	require.Equal(t, defaultMaxYAMLExpansion, options.MaxYAMLExpansion)
}

func TestWithMaxYAMLExpansionBytesValidation(t *testing.T) {
	options := applyOptions(WithMaxYAMLExpansionBytes(-1))
	require.Equal(t, defaultMaxYAMLExpansionBytes, options.MaxYAMLExpansionBytes)

	options = applyOptions(WithMaxYAMLExpansionBytes(64 << 20))
	require.Equal(t, int64(64<<20), options.MaxYAMLExpansionBytes)

	options = applyOptions(WithMaxYAMLExpansionBytes(64<<20), WithOptions(SerializerOptions{}))
	require.Equal(t, defaultMaxYAMLExpansionBytes, options.MaxYAMLExpansionBytes)
}
