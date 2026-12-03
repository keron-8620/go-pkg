package cryptoutil

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSentinel_KeySizeAndAlgorithmErrors ensures key validation failures can be
// classified with errors.Is instead of string matching.
func TestSentinel_KeySizeAndAlgorithmErrors(t *testing.T) {
	cases := []struct {
		name      string
		key       []byte
		algorithm string
		want      error
	}{
		{"aes-empty", nil, "aes", ErrEmptyKey},
		{"aes-15", make([]byte, 15), "aes-256", ErrInvalidKeySize},
		{"hmac-short", make([]byte, 15), "hmac-sha256", ErrInvalidKeySize},
		{"hmac-sha512-short", make([]byte, 31), "hmac-sha512", ErrInvalidKeySize},
		{"xchacha-wrong", make([]byte, 31), "xchacha20-poly1305", ErrInvalidKeySize},
		{"unknown", make([]byte, 32), "rot13", ErrUnsupportedAlgorithm},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateKeySize(tc.key, tc.algorithm)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
		})
	}

	require.NoError(t, ValidateKeySize(make([]byte, 32), "aes"))
	require.NoError(t, ValidateKeySize(make([]byte, 32), "hmac-sha256"))
	require.NoError(t, ValidateKeySize(make([]byte, 32), "hmac-sha512"))
	require.NoError(t, ValidateKeySize(make([]byte, 32), "xchacha20-poly1305"))
}

// TestSentinel_HMACEmptyKey ensures empty HMAC keys are reported as ErrEmptyKey
// both for unchecked construction and after Zero.
func TestSentinel_HMACEmptyKey(t *testing.T) {
	h := &HMACHasher{hmacType: HMACSHA256}
	_, err := h.Hash([]byte("data"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrEmptyKey)

	h, err = NewHMACHasher([]byte("0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)
	h.Zero()
	_, err = h.Hash([]byte("data"))
	assert.ErrorIs(t, err, ErrEmptyKey)
}

// TestSentinel_PasswordHasherParameters ensures hasher parameter and cost
// validation is classifiable.
func TestSentinel_PasswordHasherParameters(t *testing.T) {
	_, err := NewBcryptHasher(99).Hash([]byte("password"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = NewArgon2idHasherWithParams(512, 1, 1, 32, 16)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = NewScryptHasherWithParams(4, 32768, 8, 1, 32)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestKeyManager_ValidateSentinel ensures KeyManager parameter failures are
// classifiable.
func TestKeyManager_ValidateSentinel(t *testing.T) {
	require.NoError(t, NewKeyManager().Validate())

	cases := []*KeyManager{
		{saltLen: 2},
		{saltLen: 16, n: 1000, r: 8, p: 1, keyLen: 32},                                // N not a power of two
		{saltLen: 16, n: 32768, r: 64, p: 1, keyLen: 32},                              // r out of range
		{saltLen: 16, argon2Memory: 512, argon2Time: 1, argon2Threads: 1, keyLen: 32}, // memory too low
	}
	for _, km := range cases {
		err := km.Validate()
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInvalidParameter)
	}
}

// TestDigestSize ensures hashers report their output size.
func TestDigestSize(t *testing.T) {
	assert.Equal(t, sha256.Size, NewSHA256Hasher().DigestSize())
	assert.Equal(t, sha512.Size, NewSHA512Hasher().DigestSize())

	h256, err := NewHMACHasher([]byte("0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)
	assert.Equal(t, sha256.Size, h256.DigestSize())

	h512, err := NewHMACHasher(bytes.Repeat([]byte{0x42}, 32), HMACSHA512)
	require.NoError(t, err)
	assert.Equal(t, sha512.Size, h512.DigestSize())

	var nilHMAC *HMACHasher
	assert.Zero(t, nilHMAC.DigestSize())
}

// countingHasher records Hash invocations so tests can assert that
// VerifyStringAuto does not spend an extra hash just to learn the digest size.
type countingHasher struct {
	hashes int
	size   int
}

func (c *countingHasher) Hash(data []byte) ([]byte, error) {
	c.hashes++
	sum := sha256.Sum256(data)
	return sum[:c.size], nil
}

func (c *countingHasher) Verify(data, expected []byte) (bool, error) {
	got, err := c.Hash(data)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, expected) == 1, nil
}

// countingHasherWithSize additionally advertises its digest size.
type countingHasherWithSize struct {
	*countingHasher
}

func (c countingHasherWithSize) DigestSize() int { return c.size }

// TestVerifyStringAuto_HashesOnceWithDigestSize ensures the DigestSize fast path
// verifies with a single hash, while custom hashers without DigestSize fall back
// to the historical two-hash path.
func TestVerifyStringAuto_HashesOnceWithDigestSize(t *testing.T) {
	digest := sha256.Sum256([]byte("payload"))
	expected := hex.EncodeToString(digest[:])

	plain := &countingHasher{size: sha256.Size}
	ok, err := VerifyStringAuto(plain, "payload", expected)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 2, plain.hashes, "fallback path hashes once for the length and once for the check")

	sized := countingHasherWithSize{&countingHasher{size: sha256.Size}}
	ok, err = VerifyStringAuto(sized, "payload", expected)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 1, sized.hashes, "DigestSize must avoid the extra hash")
}

// TestSentinel_FileStreamErrors ensures stream header/frame corruption is
// classifiable and truncated streams are always rejected.
func TestSentinel_FileStreamErrors(t *testing.T) {
	fe := newTestEncryptor(t)
	ctx := context.Background()
	payload := bytes.Repeat([]byte("stream payload "), 4096) // ~60 KiB

	var enc bytes.Buffer
	require.NoError(t, fe.EncryptStream(ctx, bytes.NewReader(payload), &enc))
	ciphertext := append([]byte(nil), enc.Bytes()...)

	// Truncated stream.
	var out bytes.Buffer
	err := fe.DecryptStream(ctx, bytes.NewReader(ciphertext[:len(ciphertext)-5]), &out)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCiphertext)

	// Tampered ciphertext.
	tampered := append([]byte(nil), ciphertext...)
	tampered[len(tampered)-1] ^= 0xFF
	out.Reset()
	err = fe.DecryptStream(ctx, bytes.NewReader(tampered), &out)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCiphertext)

	// Unknown magic.
	out.Reset()
	err = fe.DecryptStream(ctx, bytes.NewReader(append([]byte("XXXX"), make([]byte, 64)...)), &out)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCiphertext)

	// Unsupported version.
	out.Reset()
	badVersion := make([]byte, FileHeaderSize)
	copy(badVersion[:4], FileMagic)
	badVersion[4] = 0x7F
	err = fe.DecryptStream(ctx, bytes.NewReader(badVersion), &out)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrUnsupportedFormat)
}

func writeTempFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// TestEncryptFile_RejectsNonRegularSource ensures a directory source is rejected
// before os.Open, and that a missing source reports a stat failure.
func TestEncryptFile_RejectsNonRegularSource(t *testing.T) {
	fe := newTestEncryptor(t)
	dir := t.TempDir()

	err := fe.EncryptFile(context.Background(), dir, filepath.Join(dir, "out.enc"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)

	err = fe.DecryptFile(context.Background(), dir, filepath.Join(dir, "out.dec"))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrNotRegularFile)

	err = fe.EncryptFile(context.Background(), filepath.Join(dir, "missing"), filepath.Join(dir, "out.enc"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to stat source file")
}

// TestEncryptFile_ContextAndDestinationErrors covers cancellation and
// destination-side failures without leaving temporary files behind.
func TestEncryptFile_ContextAndDestinationErrors(t *testing.T) {
	fe := newTestEncryptor(t)
	dir := t.TempDir()
	src := writeTempFile(t, dir, "plain.txt", []byte("secret"))

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	err := fe.EncryptFile(canceled, src, filepath.Join(dir, "out.enc"))
	assert.ErrorIs(t, err, context.Canceled)
	err = fe.DecryptFile(canceled, src, filepath.Join(dir, "out.dec"))
	assert.ErrorIs(t, err, context.Canceled)

	err = fe.EncryptFile(context.Background(), src, filepath.Join(dir, "missing-dir", "out.enc"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create temporary file")

	err = fe.EncryptFile(context.Background(), src, dir)
	require.Error(t, err)
}

// TestFileEncrypt_DecryptFailures ensures wrong keys and corrupted files are
// rejected with ErrInvalidCiphertext and that the destination is never created.
func TestFileEncrypt_DecryptFailures(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := writeTempFile(t, dir, "plain.txt", bytes.Repeat([]byte("file payload "), 8192))
	enc := filepath.Join(dir, "file.enc")
	dst := filepath.Join(dir, "file.dec")

	fe := newTestEncryptor(t)
	require.NoError(t, fe.EncryptFile(ctx, src, enc))

	other := newTestEncryptor(t)
	err := other.DecryptFile(ctx, enc, dst)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCiphertext)
	_, statErr := os.Stat(dst)
	assert.True(t, os.IsNotExist(statErr), "failed decryption must not leave a destination file")

	raw, err := os.ReadFile(enc)
	require.NoError(t, err)
	raw[len(raw)-1] ^= 0xFF
	require.NoError(t, os.WriteFile(enc, raw, 0o600))
	err = fe.DecryptFile(ctx, enc, dst)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidCiphertext)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "failed decryption must clean up its temporary file")
}

// TestFileEncrypt_InPlace ensures in-place encryption/decryption round-trips.
func TestFileEncrypt_InPlace(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := writeTempFile(t, dir, "inplace.txt", bytes.Repeat([]byte("in-place "), 1000))
	want, err := os.ReadFile(path)
	require.NoError(t, err)

	fe := newTestEncryptor(t)
	require.NoError(t, fe.EncryptFile(ctx, path, path))
	encrypted, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotEqual(t, want, encrypted)

	require.NoError(t, fe.DecryptFile(ctx, path, path))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// TestExtractPublicKey_Errors ensures nil and unsupported keys return errors.
func TestExtractPublicKey_Errors(t *testing.T) {
	_, err := ExtractPublicKey(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private key cannot be nil")

	_, err = ExtractPublicKey("not-a-key")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported private key type")
}

// TestHMACHasher_ConcurrentHashAndZero must be race-free: Hash takes the read
// lock while Zero takes the write lock.
func TestHMACHasher_ConcurrentHashAndZero(t *testing.T) {
	h, err := NewHMACHasher([]byte("0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			if _, err := h.Hash([]byte("data")); err != nil {
				return // Zeroed by the concurrent goroutine; expected race outcome.
			}
		}
	}()
	go func() {
		defer wg.Done()
		h.Zero()
	}()
	wg.Wait()
}
