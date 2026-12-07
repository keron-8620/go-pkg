package cryptoutil

import (
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFileInPlaceSymlinkRejected covers the data-loss case where an in-place
// operation names a symlink: the atomic rename would replace the link with the
// output and leave the target (plaintext) behind. The operation must fail
// before any output is produced, leaving both the link and its target intact.
func TestFileInPlaceSymlinkRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on some Windows configurations")
	}

	ctx := context.Background()

	setup := func(t *testing.T) (dir, real, link string) {
		t.Helper()
		dir = t.TempDir()
		real = filepath.Join(dir, "real.txt")
		link = filepath.Join(dir, "link.txt")
		require.NoError(t, os.WriteFile(real, []byte("top secret plaintext"), 0600))
		require.NoError(t, os.Symlink(real, link))
		return dir, real, link
	}

	assertUntouched := func(t *testing.T, dir, real, link string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(real)
		require.NoError(t, err)
		assert.Equal(t, want, got, "the link target must not be rewritten")

		info, err := os.Lstat(link)
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink, "the symlink must still be a symlink")

		target, err := os.Readlink(link)
		require.NoError(t, err)
		assert.Equal(t, real, target, "the symlink must still point at the original target")

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 2, "a rejected in-place operation must not leave temporary output")
	}

	t.Run("encrypt", func(t *testing.T) {
		dir, real, link := setup(t)
		want := []byte("top secret plaintext")
		fe := newTestEncryptor(t)

		err := fe.EncryptFile(ctx, link, link)
		require.ErrorIs(t, err, ErrInvalidParameter)
		assert.Contains(t, err.Error(), "symlink")

		assertUntouched(t, dir, real, link, want)

		// A symlinked source with a distinct destination is still supported.
		out := filepath.Join(dir, "out.enc")
		require.NoError(t, fe.EncryptFile(ctx, link, out))
	})

	t.Run("decrypt", func(t *testing.T) {
		dir, real, link := setup(t)
		want := []byte("top secret plaintext")
		fe := newTestEncryptor(t)

		err := fe.DecryptFile(ctx, link, link)
		require.ErrorIs(t, err, ErrInvalidParameter)
		assert.Contains(t, err.Error(), "symlink")

		assertUntouched(t, dir, real, link, want)
	})

	t.Run("missing path", func(t *testing.T) {
		dir := t.TempDir()
		missing := filepath.Join(dir, "missing.txt")
		fe := newTestEncryptor(t)

		err := fe.EncryptFile(ctx, missing, missing)
		require.Error(t, err)
		assert.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("regular file in-place", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "plain.txt")
		want := []byte("in-place still works")
		require.NoError(t, os.WriteFile(path, want, 0600))
		fe := newTestEncryptor(t)

		require.NoError(t, fe.EncryptFile(ctx, path, path))
		enc, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.NotEqual(t, want, enc)
		require.NoError(t, fe.DecryptFile(ctx, path, path))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})
}

// TestPSSOptionsHashPolicy verifies that opts.Hash cannot silently select a hash
// different from the declared one (which would bypass ValidateSignatureHash).
func TestPSSOptionsHashPolicy(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(MinRSABits)
	require.NoError(t, err)

	hash := crypto.SHA256
	digest := sha256.Sum256([]byte("RSA-PSS options hash policy"))

	_, err = SignPSS(priv, hash, digest[:], &rsa.PSSOptions{Hash: crypto.SHA1})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "does not match")

	_, err = SignPSS(priv, hash, digest[:], &rsa.PSSOptions{Hash: crypto.SHA512})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	// A matching (or zero) opts.Hash preserves the normal semantics.
	sig, err := SignPSS(priv, hash, digest[:], &rsa.PSSOptions{SaltLength: DefaultRSASaltLength, Hash: hash})
	require.NoError(t, err)

	valid, err := VerifyPSS(pub, hash, digest[:], sig, &rsa.PSSOptions{Hash: hash})
	require.NoError(t, err)
	assert.True(t, valid)

	valid, err = VerifyPSS(pub, hash, digest[:], sig, &rsa.PSSOptions{Hash: crypto.SHA1})
	require.Error(t, err)
	assert.False(t, valid)
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestValidateRSAKeySizeUpperBound ensures the MaxRSABits ceiling applies to
// loaded keys, not only to generation.
func TestValidateRSAKeySizeUpperBound(t *testing.T) {
	atLimit := &rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), MaxRSABits-1)}
	require.Equal(t, MaxRSABits, atLimit.N.BitLen())
	require.NoError(t, ValidateRSAKeySize(atLimit))

	oversized := &rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), MaxRSABits)}
	require.Equal(t, MaxRSABits+1, oversized.N.BitLen())

	err := ValidateRSAKeySize(oversized)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "too large")

	// The signing/verification helpers must surface the oversized key as a
	// configuration error instead of attempting an enormous operation.
	digest := sha256.Sum256([]byte("payload"))
	_, err = SignPSS(&rsa.PrivateKey{PublicKey: *oversized}, crypto.SHA256, digest[:], nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	valid, err := VerifyPSS(oversized, crypto.SHA256, digest[:], []byte("sig"), nil)
	require.Error(t, err)
	assert.False(t, valid)
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestHKDFRejectsWeakHashes keeps HKDF aligned with the SHA-2-only policy used
// for signatures and HMAC instead of accepting MD5/SHA-1 constructors.
func TestHKDFRejectsWeakHashes(t *testing.T) {
	secret := []byte("input keying material")

	for _, tc := range []struct {
		name string
		call func() ([]byte, error)
	}{
		{"HKDF/md5", func() ([]byte, error) { return HKDF(md5.New, secret, nil, nil, 32) }},
		{"HKDF/sha1", func() ([]byte, error) { return HKDF(sha1.New, secret, nil, nil, 32) }},
		{"HKDFExtract/md5", func() ([]byte, error) { return HKDFExtract(md5.New, secret, nil) }},
		{"HKDFExpand/sha1", func() ([]byte, error) {
			return HKDFExpand(sha1.New, make([]byte, sha1.Size), nil, 32)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.call()
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidParameter)
			assert.Contains(t, err.Error(), "SHA-2")
		})
	}

	// SHA-2 constructors remain supported.
	out, err := HKDF(sha256.New, secret, nil, nil, 32)
	require.NoError(t, err)
	assert.Len(t, out, 32)
}

// TestNilPasswordHashersWrapInvalidParameter ensures nil receivers report a
// sentinel-classified error, matching the rest of the module.
func TestNilPasswordHashersWrapInvalidParameter(t *testing.T) {
	var bcryptHasher *BcryptHasher
	_, err := bcryptHasher.Hash([]byte("password"))
	require.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "nil BcryptHasher")
	_, err = bcryptHasher.Verify([]byte("password"), []byte("hash"))
	require.ErrorIs(t, err, ErrInvalidParameter)

	var scryptHasher *ScryptHasher
	_, err = scryptHasher.Hash([]byte("password"))
	require.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "nil ScryptHasher")
	// The legacy verification path validates the hasher before using its salt
	// length; a nil receiver must fail there instead of panicking.
	_, err = scryptHasher.Verify([]byte("password"), []byte("not-a-phc-hash"))
	require.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "nil ScryptHasher")

	var argonHasher *Argon2idHasher
	_, err = argonHasher.Hash([]byte("password"))
	require.ErrorIs(t, err, ErrInvalidParameter)
	assert.Contains(t, err.Error(), "nil Argon2idHasher")
}
