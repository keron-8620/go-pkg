//go:build linux

package fileutils

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withSeekFile(t *testing.T, fn func(f *os.File, offset int64, whence int) (int64, error)) {
	t.Helper()
	old := seekFile
	seekFile = fn
	t.Cleanup(func() { seekFile = old })
}

func TestSparseFallbackUnsupported(t *testing.T) {
	withSeekFile(t, func(f *os.File, offset int64, whence int) (int64, error) {
		if whence == seekData {
			return 0, syscall.EINVAL
		}
		return f.Seek(offset, whence)
	})
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.WriteFile(src, []byte("fallback"), 0o644))
	dst := filepath.Join(root, "dst")
	require.NoError(t, CopyFileWithOptions(context.Background(), src, dst, CopyOptions{NoSync: true, Sparse: true}))
	data, err := os.ReadFile(dst)
	require.NoError(t, err)
	assert.Equal(t, "fallback", string(data))
}

func TestSparseProbeHardError(t *testing.T) {
	withSeekFile(t, func(f *os.File, offset int64, whence int) (int64, error) {
		if whence == seekData {
			return 0, io.ErrUnexpectedEOF
		}
		return f.Seek(offset, whence)
	})
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.WriteFile(src, []byte("x"), 0o644))
	err := CopyFileWithOptions(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{NoSync: true, Sparse: true})
	assert.Error(t, err)
}

func TestSparseRewindSourceError(t *testing.T) {
	withSeekFile(t, func(f *os.File, offset int64, whence int) (int64, error) {
		if whence == seekData && offset == 0 {
			return 1, nil
		}
		if whence == io.SeekStart && offset == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		return f.Seek(offset, whence)
	})
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.WriteFile(src, []byte("0123456789"), 0o644))
	err := CopyFileWithOptions(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{NoSync: true, Sparse: true})
	assert.Error(t, err)
}

func TestSparseSeekHoleError(t *testing.T) {
	withSeekFile(t, func(f *os.File, offset int64, whence int) (int64, error) {
		if whence == seekHole {
			return 0, io.ErrUnexpectedEOF
		}
		return f.Seek(offset, whence)
	})
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.WriteFile(src, []byte("0123456789"), 0o644))
	err := CopyFileWithOptions(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{NoSync: true, Sparse: true})
	assert.Error(t, err)
}

func TestSparseSeekDataError(t *testing.T) {
	withSeekFile(t, func(f *os.File, offset int64, whence int) (int64, error) {
		if whence == seekData && offset > 0 {
			return 0, io.ErrUnexpectedEOF
		}
		return f.Seek(offset, whence)
	})
	root := t.TempDir()
	src := filepath.Join(root, "sparse")
	f, err := os.Create(src)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(1<<20))
	_, err = f.WriteAt([]byte("x"), 1)
	require.NoError(t, err)
	_, err = f.WriteAt([]byte("y"), 512*1024)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	err = CopyFileWithOptions(context.Background(), src, filepath.Join(root, "dst"), CopyOptions{NoSync: true, Sparse: true})
	assert.Error(t, err)
}

func TestSparseCopyWriteError(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	require.NoError(t, os.WriteFile(src, []byte("0123456789"), 0o644))
	dst, err := os.OpenFile(filepath.Join(root, "ro-dst"), os.O_RDONLY|os.O_CREATE, 0o644)
	require.NoError(t, err)
	defer dst.Close()
	srcFile, err := os.Open(src)
	require.NoError(t, err)
	defer srcFile.Close()
	_, err = copyFileSparse(context.Background(), dst, srcFile)
	assert.Error(t, err)
}

func TestReadPrivateKeyHappyPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "id_ed25519")
	writeFile(t, path, "PRIVATE-KEY", 0o600)
	data, err := ReadPrivateKeyFile(path)
	require.NoError(t, err)
	assert.Equal(t, "PRIVATE-KEY", string(data))
}
