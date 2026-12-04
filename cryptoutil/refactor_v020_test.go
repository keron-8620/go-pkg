package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// mustBcryptHasher returns a hasher for a valid cost, failing the test otherwise.
func mustBcryptHasher(tb testing.TB, cost int) *BcryptHasher {
	tb.Helper()
	hasher, err := NewBcryptHasher(cost)
	if err != nil {
		tb.Fatalf("NewBcryptHasher(%d): %v", cost, err)
	}
	return hasher
}

// mustBcryptLegacyHasher is mustBcryptHasher with legacy truncation enabled.
func mustBcryptLegacyHasher(tb testing.TB, cost int) *BcryptHasher {
	tb.Helper()
	hasher, err := NewBcryptHasherWithLegacyTruncation(cost)
	if err != nil {
		tb.Fatalf("NewBcryptHasherWithLegacyTruncation(%d): %v", cost, err)
	}
	return hasher
}

// TestBcryptConstructorValidatesCost locks the v0.2.0 contract that invalid bcrypt
// costs fail at construction instead of producing a hasher that fails on first use.
func TestBcryptConstructorValidatesCost(t *testing.T) {
	for _, cost := range []int{bcrypt.MinCost - 1, MaxBcryptCost + 1, 99} {
		_, err := NewBcryptHasher(cost)
		require.ErrorIs(t, err, ErrInvalidParameter)
		_, err = NewBcryptHasherWithLegacyTruncation(cost)
		require.ErrorIs(t, err, ErrInvalidParameter)
	}

	_, err := NewBcryptHasherWithMaxCost(MaxBcryptCost, MaxBcryptCost-1)
	require.ErrorIs(t, err, ErrInvalidParameter)

	hasher := mustBcryptHasher(t, bcrypt.MinCost)
	hash, err := hasher.HashString("secret")
	require.NoError(t, err)
	ok, err := hasher.VerifyString("secret", hash)
	require.NoError(t, err)
	require.True(t, ok)

	// The legacy constructor still enables the documented 72-byte truncation.
	legacy := mustBcryptLegacyHasher(t, bcrypt.MinCost)
	long := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength+1)
	legacyHash, err := legacy.Hash(long)
	require.NoError(t, err)
	prefix := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength)
	ok, err = legacy.Verify(prefix, legacyHash)
	require.NoError(t, err)
	require.True(t, ok, "legacy truncation should verify the 72-byte prefix")
}

// TestScryptSaltBounds ensures the scrypt derivation path enforces the same
// [8, 1024] salt bounds that the scrypt KeyManager parameters advertise.
func TestScryptSaltBounds(t *testing.T) {
	km := NewKeyManager()
	for _, salt := range [][]byte{
		nil,
		{},
		[]byte("short"),
		bytes.Repeat([]byte("s"), MaxScryptMaterialLen+1),
	} {
		_, err := km.DeriveKeyFromBytes([]byte("password"), salt)
		require.ErrorIs(t, err, ErrInvalidParameter)
	}

	for _, size := range []int{minKDFSaltLen, MaxScryptMaterialLen} {
		key, err := km.DeriveKeyFromBytes([]byte("password"), bytes.Repeat([]byte("s"), size))
		require.NoError(t, err)
		require.Len(t, key, defaultDerivedKeyLen)
	}
}

// TestArgon2SaltBounds covers the package-level Argon2id helper's salt validation.
func TestArgon2SaltBounds(t *testing.T) {
	km := NewKeyManager()
	for _, salt := range [][]byte{nil, {}, []byte("short")} {
		_, err := km.DeriveKeyArgon2idFromBytes([]byte("password"), salt)
		require.ErrorIs(t, err, ErrInvalidParameter)
	}

	_, err := DeriveKeyArgon2id(
		[]byte("password"),
		bytes.Repeat([]byte("s"), MaxArgon2MaterialLen+1),
		MinArgon2Memory, MinArgon2Time, MinArgon2Threads, uint32(defaultDerivedKeyLen),
	)
	require.ErrorIs(t, err, ErrInvalidParameter)
}

// TestVerifySignatureNilOptsIsPSSOnly locks the removal of the implicit
// PSS-to-PKCS#1-v1.5 verification fallback.
func TestVerifySignatureNilOptsIsPSSOnly(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	digest := sha256.Sum256([]byte("pss-only default"))

	pssSig, err := Sign(priv, crypto.SHA256, digest[:], nil)
	require.NoError(t, err)
	ok, err := VerifySignature(&priv.PublicKey, crypto.SHA256, digest[:], pssSig, nil)
	require.NoError(t, err)
	require.True(t, ok)

	pkcs1Sig, err := SignPKCS1v15(priv, crypto.SHA256, digest[:])
	require.NoError(t, err)
	ok, err = VerifySignature(&priv.PublicKey, crypto.SHA256, digest[:], pkcs1Sig, nil)
	require.NoError(t, err)
	require.False(t, ok, "nil opts must not accept a PKCS#1 v1.5 signature")

	ok, err = VerifySignature(&priv.PublicKey, crypto.SHA256, digest[:], pkcs1Sig, &RSASignatureOptions{Scheme: RSASchemePKCS1v15})
	require.NoError(t, err)
	require.True(t, ok)
}

// TestEncryptStreamChunkLimit checks the encryption-side chunk ceiling.
func TestEncryptStreamChunkLimit(t *testing.T) {
	enc, err := NewAESFileEncryptor(bytes.Repeat([]byte{0x42}, 32))
	require.NoError(t, err)
	defer enc.Zero()
	enc.chunkLimit = 1

	plaintext := bytes.Repeat([]byte("a"), FileChunkSize+1)
	err = enc.EncryptStream(context.Background(), bytes.NewReader(plaintext), io.Discard)
	require.ErrorIs(t, err, ErrNonceExhausted)
}

// TestDecryptStreamChunkLimit checks that decryption enforces the same per-stream
// chunk ceiling as encryption instead of consuming an unbounded number of frames.
func TestDecryptStreamChunkLimit(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	enc, err := NewAESFileEncryptor(key)
	require.NoError(t, err)
	defer enc.Zero()

	plaintext := bytes.Repeat([]byte("a"), FileChunkSize+1) // two frames
	var ciphertext bytes.Buffer
	require.NoError(t, enc.EncryptStream(context.Background(), bytes.NewReader(plaintext), &ciphertext))

	dec, err := NewAESFileEncryptor(key)
	require.NoError(t, err)
	defer dec.Zero()
	dec.chunkLimit = 1

	var out bytes.Buffer
	err = dec.DecryptStream(context.Background(), bytes.NewReader(ciphertext.Bytes()), &out)
	require.ErrorIs(t, err, ErrTooManyChunks)
	require.Len(t, out.Bytes(), FileChunkSize, "only the first authenticated chunk may be flushed")
}

// TestFileOperationsRejectNonRegularSource covers the source checks shared by the
// file helpers.
func TestFileOperationsRejectNonRegularSource(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0x42}, 32)

	err := EncryptFile(context.Background(), key, dir, filepath.Join(dir, "out.enc"))
	require.ErrorIs(t, err, ErrNotRegularFile)

	err = DecryptFile(context.Background(), key, dir, filepath.Join(dir, "out.dec"))
	require.ErrorIs(t, err, ErrNotRegularFile)
}

// TestFileOperationsRejectUnreadableSource exercises the open-error branch that
// the Stat-only check cannot reach.
func TestFileOperationsRejectUnreadableSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode-000 files")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "unreadable.txt")
	require.NoError(t, os.WriteFile(src, []byte("secret"), 0o000))
	t.Cleanup(func() { _ = os.Chmod(src, 0o600) })

	key := bytes.Repeat([]byte{0x42}, 32)
	err := EncryptFile(context.Background(), key, src, filepath.Join(dir, "out.enc"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrNotRegularFile)
}
