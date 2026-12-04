package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// TestRSAOptionsMustPinScheme locks the post-0.1.1 contract: a non-nil
// RSASignatureOptions must pin an exact scheme for both signing and verification,
// while nil opts keeps the documented PSS default / dual-verification fallback.
func TestRSAOptionsMustPinScheme(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	digest := sha256.Sum256([]byte("rsa options payload"))

	// nil opts: PSS by default, dual verification on the other end.
	sig, err := Sign(priv, crypto.SHA256, digest[:], nil)
	require.NoError(t, err)
	ok, err := VerifySignature(pub, crypto.SHA256, digest[:], sig, nil)
	require.NoError(t, err)
	require.True(t, ok)

	// Fully pinned PKCS#1 v1.5 round trip.
	pkcs1 := &RSASignatureOptions{Scheme: RSASchemePKCS1v15}
	sig, err = Sign(priv, crypto.SHA256, digest[:], pkcs1)
	require.NoError(t, err)
	ok, err = VerifySignature(pub, crypto.SHA256, digest[:], sig, pkcs1)
	require.NoError(t, err)
	require.True(t, ok)

	// Empty, partial, or misspelled options must be rejected on both sides
	// instead of silently defaulting or weakening verification.
	invalid := []*RSASignatureOptions{
		{},
		{SaltLength: 32},
		{Scheme: "pss"},
		{Scheme: "PSS "},
		{Scheme: "PKCS1v15 "},
	}
	for _, opts := range invalid {
		_, err := Sign(priv, crypto.SHA256, digest[:], opts)
		require.ErrorIs(t, err, ErrInvalidParameter, "Sign opts %+v", opts)
		_, err = VerifySignature(pub, crypto.SHA256, digest[:], sig, opts)
		require.ErrorIs(t, err, ErrInvalidParameter, "Verify opts %+v", opts)
	}
}

// TestGenerateECDSAKeyPairRejectsSpoofedCurveName ensures the generator uses the
// same identity-based curve policy as signing/verification: a wrapper reporting a
// standard Params().Name is not accepted.
func TestGenerateECDSAKeyPairRejectsSpoofedCurveName(t *testing.T) {
	wrapper := struct{ elliptic.Curve }{Curve: elliptic.P256()}
	require.Equal(t, "P-256", wrapper.Params().Name)

	_, _, err := GenerateECDSAKeyPair(wrapper)
	require.ErrorIs(t, err, ErrUnsupportedAlgorithm)

	// The standard instances still work.
	_, _, err = GenerateECDSAKeyPair(elliptic.P384())
	require.NoError(t, err)
}

// TestAESGCMNonceBudget verifies the enforced per-key encryption budget, including
// concurrent callers, instead of relying on the documented 2^32 guidance alone.
func TestAESGCMNonceBudget(t *testing.T) {
	cipher, err := NewAESGCMCipher(make([]byte, 32))
	require.NoError(t, err)

	cipher.limit = 2
	_, err = cipher.Encrypt([]byte("one"))
	require.NoError(t, err)
	_, err = cipher.Encrypt([]byte("two"))
	require.NoError(t, err)
	_, err = cipher.Encrypt([]byte("three"))
	require.ErrorIs(t, err, ErrNonceExhausted)

	// Concurrent callers must not exceed the budget either.
	cipher2, err := NewAESGCMCipher(make([]byte, 32))
	require.NoError(t, err)
	cipher2.limit = 50

	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures int
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := cipher2.Encrypt([]byte("x")); err != nil {
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 50, failures)

	var nilCipher *AESGCMCipher
	_, err = nilCipher.Encrypt(nil)
	require.ErrorIs(t, err, ErrInvalidParameter)
}

// TestHMACDigestSizeUnconfigured ensures an unconfigured hasher reports no digest
// size rather than guessing SHA-256.
func TestHMACDigestSizeUnconfigured(t *testing.T) {
	var zero HMACHasher
	require.Zero(t, zero.DigestSize())
	_, err := zero.Hash([]byte("x"))
	require.Error(t, err)

	var nilH *HMACHasher
	require.Zero(t, nilH.DigestSize())

	h256, err := NewHMACHasher(make([]byte, 16), HMACSHA256)
	require.NoError(t, err)
	require.Equal(t, 32, h256.DigestSize())

	h512, err := NewHMACHasher(make([]byte, 32), HMACSHA512)
	require.NoError(t, err)
	require.Equal(t, 64, h512.DigestSize())
}

// TestPadRuneSemantics aligns PadRight/PadLeft with TruncateString: both measure
// length in Unicode characters, not bytes.
func TestPadRuneSemantics(t *testing.T) {
	require.Equal(t, "你好**", PadRight("你好", '*', 4))
	require.Equal(t, "**你好", PadLeft("你好", '*', 4))
	require.Equal(t, "你好", PadRight("你好", '*', 2))
	require.Equal(t, "你好", PadLeft("你好", '*', 1))
	require.Equal(t, "abc00", PadRight("abc", '0', 5))
	require.Equal(t, "00abc", PadLeft("abc", '0', 5))
}

// TestBcryptPasswordLengthLimit rejects input that bcrypt would silently truncate.
func TestBcryptPasswordLengthLimit(t *testing.T) {
	hasher := NewBcryptHasher(bcrypt.MinCost)

	atLimit := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength)
	hash, err := hasher.Hash(atLimit)
	require.NoError(t, err)
	ok, err := hasher.Verify(atLimit, hash)
	require.NoError(t, err)
	require.True(t, ok)

	overLimit := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength+1)
	_, err = hasher.Hash(overLimit)
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = hasher.Verify(overLimit, hash)
	require.ErrorIs(t, err, ErrInvalidParameter)

	// Legacy compatibility is opt-in: it truncates to the bcrypt limit so a
	// legacy store can keep verifying, while new passwords stay protected.
	legacy := NewBcryptHasherWithLegacyTruncation(bcrypt.MinCost)
	longer := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength+8)
	legacyHash, err := legacy.Hash(longer)
	require.NoError(t, err)
	ok, err = legacy.Verify(longer, legacyHash)
	require.NoError(t, err)
	require.True(t, ok)
	// Anything sharing the first 72 bytes also matches, which is exactly the
	// historical truncation behavior callers opt into.
	prefix := bytes.Repeat([]byte("a"), MaxBcryptPasswordLength)
	ok, err = legacy.Verify(prefix, legacyHash)
	require.NoError(t, err)
	require.True(t, ok)

}

// TestNewKeyManagerWithParamsValidates ensures invalid scrypt parameters fail at
// construction instead of producing a manager that fails on first use.
func TestNewKeyManagerWithParamsValidates(t *testing.T) {
	km, err := NewKeyManagerWithParams(16, 16384, 8, 1, 32)
	require.NoError(t, err)
	require.NotNil(t, km)
	require.NoError(t, km.Validate())

	_, err = NewKeyManagerWithParams(16, 3, 8, 1, 32)
	require.ErrorIs(t, err, ErrInvalidParameter)

	_, err = NewKeyManagerWithParams(16, 16384, 8, 1, 8)
	require.ErrorIs(t, err, ErrInvalidParameter)

	_, err = NewKeyManagerWithParams(0, 16384, 8, 1, 32)
	require.ErrorIs(t, err, ErrInvalidParameter)
}

// TestResolveKeyBytesOnlyTreatsDecodablePEMAsInline exercises the PEM-detection
// fix: a path containing "-----BEGIN" is read from disk, not mistaken for inline PEM.
func TestResolveKeyBytesOnlyTreatsDecodablePEMAsInline(t *testing.T) {
	dir := t.TempDir()
	pemBytes := []byte("-----BEGIN TEST KEY-----\nAAAA\n-----END TEST KEY-----\n")

	inline, err := ResolveKeyBytes(string(pemBytes))
	require.NoError(t, err)
	require.Equal(t, bytes.TrimSpace(pemBytes), inline)

	path := filepath.Join(dir, "key-----BEGIN")
	require.NoError(t, os.WriteFile(path, pemBytes, 0o600))
	fromFile, err := ResolveKeyBytes(path)
	require.NoError(t, err)
	require.Equal(t, pemBytes, fromFile)

	_, err = ResolveKeyBytes(filepath.Join(dir, "missing-----BEGIN"))
	require.Error(t, err)

	// Malformed inline PEM is a PEM problem, not a missing-file problem.
	_, err = ResolveKeyBytes("-----BEGIN TEST KEY-----\nnot-valid-base64!!!\n-----END TEST KEY-----")
	require.ErrorIs(t, err, ErrInvalidParameter)
	require.Contains(t, err.Error(), "not a valid PEM block")
}

// TestParsePrivateKeyPEMRejectsEncryptedLegacy covers RFC 1423 encrypted PEM.
func TestParsePrivateKeyPEMRejectsEncryptedLegacy(t *testing.T) {
	encrypted := []byte("-----BEGIN RSA PRIVATE KEY-----\n" +
		"Proc-Type: 4,ENCRYPTED\n" +
		"DEK-Info: AES-256-CBC,00112233445566778899AABBCCDDEEFF\n\n" +
		"AAAA\n" +
		"-----END RSA PRIVATE KEY-----\n")

	_, err := ParsePrivateKeyPEM(encrypted)
	require.ErrorIs(t, err, ErrUnsupportedAlgorithm)
}

// TestRandomRequestBounds rejects oversized random requests before allocating.
func TestRandomRequestBounds(t *testing.T) {
	_, err := GenerateRandomBytes(MaxRandomBytes + 1)
	require.ErrorIs(t, err, ErrInvalidParameter)

	_, err = GenerateRandomAlphanumeric(MaxRandomBytes + 1)
	require.ErrorIs(t, err, ErrInvalidParameter)

	_, err = GenerateRandomBase64(MaxRandomBytes + 1)
	require.ErrorIs(t, err, ErrInvalidParameter)

	// The boundary itself is still accepted.
	b, err := GenerateRandomBytes(MaxRandomBytes)
	require.NoError(t, err)
	require.Len(t, b, MaxRandomBytes)
	ZeroBytes(b)
}

// TestAEADAuthenticationFailureCarriesSentinel locks the post-0.1.1 contract: every
// AEAD authentication failure is classifiable with errors.Is(err, ErrInvalidCiphertext),
// whether the tag is corrupted, the key is wrong, the AAD differs, or the input is
// truncated / not valid base64. Previously only the "too short" branch carried it.
func TestAEADAuthenticationFailureCarriesSentinel(t *testing.T) {
	key, err := GenerateRandomBytes(32)
	require.NoError(t, err)
	otherKey, err := GenerateRandomBytes(32)
	require.NoError(t, err)

	// AEADCipher does not expose the string helpers; dispatch on the concrete type.
	decryptString := func(c AEADCipher, s string) (string, error) {
		switch v := c.(type) {
		case *AESGCMCipher:
			return v.DecryptString(s)
		case *XChaCha20Poly1305Cipher:
			return v.DecryptString(s)
		default:
			return "", sentinelf(ErrUnsupportedAlgorithm, "unexpected cipher type %T", c)
		}
	}

	factories := map[string]func([]byte) (AEADCipher, error){
		"AESGCM":            func(k []byte) (AEADCipher, error) { return NewAESGCMCipher(k) },
		"XChaCha20Poly1305": func(k []byte) (AEADCipher, error) { return NewXChaCha20Poly1305Cipher(k) },
	}

	for name, newCipher := range factories {
		t.Run(name, func(t *testing.T) {
			c, err := newCipher(key)
			require.NoError(t, err)
			other, err := newCipher(otherKey)
			require.NoError(t, err)

			ct, err := c.EncryptWithAAD([]byte("sentinel payload"), []byte("aad"))
			require.NoError(t, err)

			// Corrupted authentication tag.
			tampered := append([]byte(nil), ct...)
			tampered[len(tampered)-1] ^= 0x01
			_, err = c.DecryptWithAAD(tampered, []byte("aad"))
			require.ErrorIs(t, err, ErrInvalidCiphertext)

			// Ciphertext decrypted under the wrong key.
			_, err = other.DecryptWithAAD(ct, []byte("aad"))
			require.ErrorIs(t, err, ErrInvalidCiphertext)

			// Correct key, mismatched AAD.
			_, err = c.DecryptWithAAD(ct, []byte("other aad"))
			require.ErrorIs(t, err, ErrInvalidCiphertext)

			// Truncated ciphertext body.
			_, err = c.DecryptWithAAD(ct[:len(ct)-4], []byte("aad"))
			require.ErrorIs(t, err, ErrInvalidCiphertext)

			// String helpers: tampered payload and invalid base64.
			_, err = decryptString(c, base64.StdEncoding.EncodeToString(tampered))
			require.ErrorIs(t, err, ErrInvalidCiphertext)
			_, err = decryptString(c, "not base64 !!!")
			require.ErrorIs(t, err, ErrInvalidCiphertext)
			_, err = DecryptString(c, "not base64 !!!")
			require.ErrorIs(t, err, ErrInvalidCiphertext)
		})
	}
}

// TestNilCipherReceiversReturnErrors pins the nil-receiver contract: a nil cipher reports
// ErrInvalidParameter instead of panicking with a nil pointer dereference.
func TestNilCipherReceiversReturnErrors(t *testing.T) {
	var aesCipher *AESGCMCipher
	var xCipher *XChaCha20Poly1305Cipher

	_, err := aesCipher.EncryptWithAAD([]byte("x"), nil)
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = aesCipher.DecryptWithAAD(make([]byte, 28), nil)
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = aesCipher.Decrypt(make([]byte, 28))
	require.ErrorIs(t, err, ErrInvalidParameter)

	_, err = xCipher.EncryptWithAAD([]byte("x"), nil)
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = xCipher.DecryptWithAAD(make([]byte, 40), nil)
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = xCipher.Decrypt(make([]byte, 40))
	require.ErrorIs(t, err, ErrInvalidParameter)

	// Missing cipher is a parameter error for the package-level helpers too.
	_, err = EncryptString(nil, "x")
	require.ErrorIs(t, err, ErrInvalidParameter)
	_, err = DecryptString(nil, "AAAA")
	require.ErrorIs(t, err, ErrInvalidParameter)
}

// countingFormattedHasher only produces self-describing hash strings and counts Hash
// calls, so a test can prove VerifyStringAuto never derives a digest it cannot use.
type countingFormattedHasher struct {
	hashCalls int
}

func (h *countingFormattedHasher) Hash([]byte) ([]byte, error) {
	h.hashCalls++
	return []byte("$fake$digest"), nil
}

func (h *countingFormattedHasher) Verify([]byte, []byte) (bool, error) { return false, nil }

func (h *countingFormattedHasher) HashIsFormatted() bool { return true }

// TestVerifyStringAutoRejectsRawDigestForFormattedHasher covers the short-circuit that
// keeps a PHC-style hasher from running an expensive KDF on a non-PHC input.
func TestVerifyStringAutoRejectsRawDigestForFormattedHasher(t *testing.T) {
	h := &countingFormattedHasher{}

	// 32-byte raw digest, hex encoded: valid hex, but unusable for a formatted hasher.
	ok, err := VerifyStringAuto(h, "secret", "3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea")
	require.False(t, ok)
	require.ErrorIs(t, err, ErrInvalidHashFormat)
	require.Zero(t, h.hashCalls, "VerifyStringAuto must not derive a digest for a formatted-only hasher")

	// A formatted (PHC-shaped) input still reaches the hasher's own Verify.
	ok, err = VerifyStringAuto(h, "secret", "$fake$digest")
	require.NoError(t, err)
	require.False(t, ok)
}

// TestIsValidHexTrimsWhitespace keeps IsValidHex consistent with DecodeHex.
func TestIsValidHexTrimsWhitespace(t *testing.T) {
	require.True(t, IsValidHex(" deadBEEF "))
	require.True(t, IsValidHex("\tdeadBEEF\n"))
	require.False(t, IsValidHex("   "))
	require.False(t, IsValidHex(""))
	require.False(t, IsValidHex("xyz"))

	_, err := DecodeHex(" deadBEEF ")
	require.NoError(t, err)
}

// TestEncryptStreamChunkBudget pins the AES-GCM per-key invocation bound on the file
// stream: exceeding the chunk budget fails with ErrNonceExhausted instead of silently
// reusing nonces. The unexported chunkLimit is lowered the same way the AEAD budget
// tests lower theirs.
func TestEncryptStreamChunkBudget(t *testing.T) {
	key, err := GenerateRandomBytes(32)
	require.NoError(t, err)
	fe, err := NewAESFileEncryptor(key)
	require.NoError(t, err)
	defer fe.Zero()

	fe.chunkLimit = 2

	plaintext := make([]byte, 3*FileChunkSize)
	var out bytes.Buffer
	err = fe.EncryptStream(context.Background(), bytes.NewReader(plaintext), &out)
	require.ErrorIs(t, err, ErrNonceExhausted)

	// The same encryptor still accepts a stream that fits under the limit.
	fe.chunkLimit = 3
	out.Reset()
	err = fe.EncryptStream(context.Background(), bytes.NewReader(plaintext[:2*FileChunkSize]), &out)
	require.NoError(t, err)

	// The default limit applies when the field is left at its zero value.
	fe.chunkLimit = 0
	out.Reset()
	err = fe.EncryptStream(context.Background(), bytes.NewReader(plaintext[:FileChunkSize]), &out)
	require.NoError(t, err)
}
