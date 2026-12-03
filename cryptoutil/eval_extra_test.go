package cryptoutil

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errWriter fails on the first Write, exercising stream write-error paths.
type errWriter struct{}

func (errWriter) Write(p []byte) (int, error) { return 0, errors.New("synthetic write failure") }

// errReader fails after returning some bytes, exercising stream read-error paths.
type errReader struct{ sent bool }

func (r *errReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		copy(p, "partial")
		return len("partial"), nil
	}
	return 0, errors.New("synthetic read failure")
}

func TestValidateKeySize_Classification(t *testing.T) {
	t.Run("unknown algorithm", func(t *testing.T) {
		err := ValidateKeySize(make([]byte, 16), "rot13")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsupportedAlgorithm)
	})
	t.Run("empty key", func(t *testing.T) {
		err := ValidateKeySize(nil, "aes")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrEmptyKey)
	})
	t.Run("wrong size for parametrized algorithm", func(t *testing.T) {
		err := ValidateKeySize(make([]byte, 24), "aes-128")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidKeySize)
	})
}

func TestEncryptFile_RejectsNonRegularSources(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	dir := t.TempDir()

	err := EncryptFile(context.Background(), key, dir, filepath.Join(dir, "out.grain"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)

	err = DecryptFile(context.Background(), key, dir, filepath.Join(dir, "out.bin"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)
}

func TestEncryptFile_MissingSource(t *testing.T) {
	fe := newTestEncryptor(t)
	dir := t.TempDir()
	err := fe.EncryptFile(context.Background(), filepath.Join(dir, "missing.txt"), filepath.Join(dir, "out.grain"))
	require.Error(t, err)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestEncryptFile_CancelledContext(t *testing.T) {
	fe := newTestEncryptor(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "in.txt")
	require.NoError(t, os.WriteFile(src, []byte("data"), 0600))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := fe.EncryptFile(ctx, src, filepath.Join(dir, "out.grain"))
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestStreamWriteAndReadFailures(t *testing.T) {
	fe := newTestEncryptor(t)

	t.Run("encrypt write failure", func(t *testing.T) {
		err := fe.EncryptStream(context.Background(), bytes.NewReader([]byte("payload")), errWriter{})
		require.Error(t, err)
	})

	t.Run("encrypt read failure", func(t *testing.T) {
		var out bytes.Buffer
		err := fe.EncryptStream(context.Background(), &errReader{}, &out)
		require.Error(t, err)
	})

	t.Run("decrypt write failure", func(t *testing.T) {
		var ciphertext bytes.Buffer
		require.NoError(t, fe.EncryptStream(context.Background(), bytes.NewReader([]byte("payload")), &ciphertext))
		err := fe.DecryptStream(context.Background(), bytes.NewReader(ciphertext.Bytes()), errWriter{})
		require.Error(t, err)
	})

	t.Run("decrypt read failure", func(t *testing.T) {
		err := fe.DecryptStream(context.Background(), &errReader{}, &bytes.Buffer{})
		require.Error(t, err)
	})
}
