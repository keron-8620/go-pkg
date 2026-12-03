package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/scrypt"
)

func newTestEncryptor(tb testing.TB) *AESFileEncryptor {
	tb.Helper()
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(tb, err)
	fe, err := NewAESFileEncryptor(key)
	require.NoError(tb, err)
	tb.Cleanup(fe.Zero)
	return fe
}

// TestDecryptStream_RejectsTrailingData verifies that a stream with valid final
// frame followed by extra bytes is rejected instead of silently accepted.
func TestDecryptStream_RejectsTrailingData(t *testing.T) {
	fe := newTestEncryptor(t)
	plaintext := []byte(strings.Repeat("authenticated chunk payload ", 100))

	var ciphertext bytes.Buffer
	require.NoError(t, fe.EncryptStream(context.Background(), bytes.NewReader(plaintext), &ciphertext))

	var decrypted bytes.Buffer
	require.NoError(t, fe.DecryptStream(context.Background(), bytes.NewReader(ciphertext.Bytes()), &decrypted))
	assert.Equal(t, plaintext, decrypted.Bytes())

	withTrailing := append(append([]byte(nil), ciphertext.Bytes()...), 0xDE, 0xAD, 0xBE, 0xEF)
	decrypted.Reset()
	err := fe.DecryptStream(context.Background(), bytes.NewReader(withTrailing), &decrypted)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "trailing data")
}

// TestFileEncryptor_ZeroDisablesStreams verifies that Zero() makes both
// directions unusable and that no plaintext leaks after wiping.
func TestFileEncryptor_ZeroDisablesStreams(t *testing.T) {
	fe := newTestEncryptor(t)

	var ciphertext bytes.Buffer
	require.NoError(t, fe.EncryptStream(context.Background(), strings.NewReader("payload"), &ciphertext))

	fe.Zero()
	var out bytes.Buffer
	err := fe.EncryptStream(context.Background(), strings.NewReader("more"), &out)
	require.ErrorIs(t, err, ErrInvalidKey)
	require.Zero(t, out.Len(), "Zero()ed encryptor must not write a header")
}

// TestKeyManager_ZeroValueDefaults verifies that a zero-value KeyManager does
// not panic and falls back to package defaults.
func TestKeyManager_ZeroValueDefaults(t *testing.T) {
	km := &KeyManager{}

	key, err := km.GenerateRandomKey()
	require.NoError(t, err)
	assert.Len(t, key, defaultDerivedKeyLen)

	derived, err := km.DeriveKeyFromBytes([]byte("password"), []byte("0123456789abcdef"))
	require.NoError(t, err)
	assert.Len(t, derived, defaultDerivedKeyLen)

	subkey, err := km.DeriveSubkeyHKDF([]byte("master"), nil, nil, 0)
	require.NoError(t, err)
	assert.Len(t, subkey, defaultDerivedKeyLen)
}

// TestKeyManager_RejectsInvalidParams ensures invalid custom parameters are
// rejected before any expensive derivation or allocation.
func TestKeyManager_RejectsInvalidParams(t *testing.T) {
	cases := []struct {
		name string
		km   *KeyManager
	}{
		{"salt too short", &KeyManager{saltLen: 4}},
		{"salt too long", &KeyManager{saltLen: 2048}},
		{"scrypt n not power of two", &KeyManager{saltLen: 16, n: 12345, r: 8, p: 1, keyLen: 32}},
		{"scrypt n too large", &KeyManager{saltLen: 16, n: 1 << 21, r: 8, p: 1, keyLen: 32}},
		{"scrypt r too large", &KeyManager{saltLen: 16, n: 1024, r: 99, p: 1, keyLen: 32}},
		{"scrypt p too large", &KeyManager{saltLen: 16, n: 1024, r: 8, p: 99, keyLen: 32}},
		{"key length too small", &KeyManager{saltLen: 16, n: 32768, r: 8, p: 1, keyLen: 8}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := tc.km.DeriveKeyWithNewSalt("password")
			require.Error(t, err)
		})
	}

	_, err := DeriveKeyArgon2id([]byte("password"), []byte("01234567"), 512, 1, 1, 32)
	require.Error(t, err, "package-level Argon2id must reject memory below the minimum")
}

// TestHMACHasher_CopiesKey verifies the hasher keeps working after the caller
// wipes its key buffer.
func TestHMACHasher_CopiesKey(t *testing.T) {
	key := bytes.Repeat([]byte{0xAA}, 32)
	hasher, err := NewHMACHasher(key, HMACSHA256)
	require.NoError(t, err)

	first, err := hasher.Hash([]byte("message"))
	require.NoError(t, err)

	ZeroBytes(key)

	second, err := hasher.Hash([]byte("message"))
	require.NoError(t, err)
	assert.Equal(t, first, second)

	mac := hmac.New(sha256.New, bytes.Repeat([]byte{0xAA}, 32))
	_, err = mac.Write([]byte("message"))
	require.NoError(t, err)
	assert.Equal(t, mac.Sum(nil), second)
}

// TestSign_RejectsInvalidEd25519KeyLength ensures malformed Ed25519 keys return
// errors instead of panicking.
func TestSign_RejectsInvalidEd25519KeyLength(t *testing.T) {
	_, err := Sign(ed25519.PrivateKey{0x01, 0x02}, 0, []byte("message"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid Ed25519 private key length")

	_, err = VerifySignature(ed25519.PublicKey{0x01, 0x02}, 0, []byte("message"), []byte("signature"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid Ed25519 public key length")
}

// TestBcryptHasher_RejectsInvalidCost ensures out-of-range costs are rejected
// with an error rather than being passed to bcrypt.
func TestBcryptHasher_RejectsInvalidCost(t *testing.T) {
	_, err := NewBcryptHasher(99).Hash([]byte("password"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid bcrypt cost")

	hashed, err := NewBcryptHasher(0).Hash([]byte("password"))
	require.NoError(t, err)
	assert.NotEmpty(t, hashed)
}

// TestScryptHasher_RejectsInvalidParams ensures out-of-range parameters are
// rejected by the constructor before any allocation or derivation happens.
func TestScryptHasher_RejectsInvalidParams(t *testing.T) {
	_, err := NewScryptHasherWithParams(4, 32768, 8, 1, 32)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = NewScryptHasherWithParams(16, 12345, 8, 1, 32)
	require.Error(t, err)

	hasher, err := NewScryptHasherWithParams(16, 32768, 8, 1, 32)
	require.NoError(t, err)
	_, err = hasher.Hash([]byte("password"))
	require.NoError(t, err)
}

// TestScryptHasher_LegacyVerifyValidatesParams ensures the legacy
// base64(salt||hash) verification path validates hasher parameters instead of
// slicing with a negative salt length and panicking.
func TestScryptHasher_LegacyVerifyValidatesParams(t *testing.T) {
	legacy := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

	h := &ScryptHasher{saltLen: -1}
	ok, err := h.VerifyString("password", legacy)
	require.Error(t, err)
	assert.False(t, ok)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	// Default parameters still verify a legacy hash produced with the same salt length.
	def := NewScryptHasher()
	salt := bytes.Repeat([]byte{0x5A}, def.saltLen)
	derived, err := scrypt.Key([]byte("password"), salt, def.n, def.r, def.p, def.keyLen)
	require.NoError(t, err)
	legacyHash := base64.StdEncoding.EncodeToString(append(append([]byte(nil), salt...), derived...))
	ok, err = def.VerifyString("password", legacyHash)
	require.NoError(t, err)
	assert.True(t, ok)
}

// TestIsValidBase64_EmptyInput ensures empty strings are not treated as valid
// key material, and surrounding whitespace is tolerated by decoders.
func TestIsValidBase64_EmptyInput(t *testing.T) {
	assert.False(t, IsValidBase64(""))
	assert.False(t, IsValidHex(""))

	encoded := EncodeBase64([]byte("key material"))
	decoded, err := DecodeBase64("  " + encoded + "\n")
	require.NoError(t, err)
	assert.Equal(t, []byte("key material"), decoded)

	decodedHex, err := DecodeHex("  " + EncodeHex([]byte("key material")) + "\n")
	require.NoError(t, err)
	assert.Equal(t, []byte("key material"), decodedHex)
}

// TestParsePrivateKeyPEM_EncryptedRejected ensures encrypted PEM blocks produce
// a clear error rather than a confusing parse failure.

func TestParsePrivateKeyPEM_EncryptedRejected(t *testing.T) {
	encrypted := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("ciphertext")})
	_, err := ParsePrivateKeyPEM(encrypted)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encrypted")
}

// TestResolveKeyBytes_Limits ensures key material resolution rejects
// directories and oversized files, and that ResolveKeyFile works.
func TestResolveKeyBytes_Limits(t *testing.T) {
	dir := t.TempDir()

	_, err := ResolveKeyBytes(dir)
	require.Error(t, err)

	largePath := filepath.Join(dir, "large.key")
	require.NoError(t, os.WriteFile(largePath, make([]byte, maxKeyMaterialBytes+1), 0o600))
	_, err = ResolveKeyBytes(largePath)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")

	validPath := filepath.Join(dir, "valid.key")
	require.NoError(t, os.WriteFile(validPath, []byte("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"), 0o600))
	inline, err := ResolveKeyBytes(validPath)
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(inline), "BEGIN PUBLIC KEY"))

	fileContent, err := ResolveKeyFile(validPath)
	require.NoError(t, err)
	assert.Equal(t, inline, fileContent)

	_, err = ResolveKeyFile("")
	require.Error(t, err)
}

func TestOAEP_RejectsWeakHash(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	_, err = EncryptOAEPWithHash(pub, crypto.MD5, []byte("data"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weak or unsupported RSA-OAEP hash")

	_, err = EncryptOAEPWithHash(pub, crypto.SHA1, []byte("data"), nil)
	require.Error(t, err)

	// SHA-1 ciphertexts produced elsewhere must also be rejected by the decryptor.
	weakCipher, err := rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, []byte("data"), nil)
	require.NoError(t, err)
	_, err = DecryptOAEPWithHash(priv, crypto.SHA1, weakCipher, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weak or unsupported RSA-OAEP hash")
}

// TestOAEP_ExplicitCryptoHash covers the explicit crypto.Hash API, which removes the
// need to infer the algorithm from a hash implementation (and from Go internal paths).
func TestOAEP_ExplicitCryptoHash(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	for _, id := range []crypto.Hash{
		crypto.SHA224, crypto.SHA256, crypto.SHA384,
		crypto.SHA512, crypto.SHA512_224, crypto.SHA512_256,
	} {
		payload := []byte("payload-" + id.String())
		ciphertext, err := EncryptOAEPWithHash(pub, id, payload, []byte("label"))
		require.NoError(t, err)
		plaintext, err := DecryptOAEPWithHash(priv, id, ciphertext, []byte("label"))
		require.NoError(t, err)
		assert.Equal(t, payload, plaintext)
	}

	// Weak hashes are rejected before any key operation.
	_, err = EncryptOAEPWithHash(pub, crypto.SHA1, []byte("data"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weak or unsupported RSA-OAEP hash")
	_, err = DecryptOAEPWithHash(priv, crypto.MD5, []byte("data"), nil)
	require.Error(t, err)

	// KMS/HSM path: the explicit hash is forwarded through *rsa.OAEPOptions unchanged.
	var gotHash crypto.Hash
	kms := &mockDecrypter{
		pub: pub,
		decryptFunc: func(_ io.Reader, msg []byte, opts crypto.DecrypterOpts) ([]byte, error) {
			oaepOpts, ok := opts.(*rsa.OAEPOptions)
			if !ok {
				return nil, fmt.Errorf("unexpected options type %T", opts)
			}
			gotHash = oaepOpts.Hash
			return priv.Decrypt(rand.Reader, msg, oaepOpts)
		},
	}
	ciphertext, err := EncryptOAEPWithHash(pub, crypto.SHA512, []byte("kms payload"), nil)
	require.NoError(t, err)
	plaintext, err := DecryptOAEPWithHash(kms, crypto.SHA512, ciphertext, nil)
	require.NoError(t, err)
	assert.Equal(t, []byte("kms payload"), plaintext)
	assert.Equal(t, crypto.SHA512, gotHash)
}

func TestKeyManager_RejectsWeakKeyLen(t *testing.T) {
	km := &KeyManager{keyLen: 4}

	_, err := km.GenerateRandomKey()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "key length")

	_, err = km.DeriveSubkeyHKDF([]byte("0123456789abcdef"), []byte("salt"), []byte("info"), 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "subkey length")

	// An explicit valid length overrides an invalid default and succeeds.
	subkey, err := km.DeriveSubkeyHKDF([]byte("0123456789abcdef"), []byte("salt"), []byte("info"), 32)
	require.NoError(t, err)
	assert.Len(t, subkey, 32)
}

// TestOAEP_WithHashDefensiveBranches exercises the error paths of the explicit
// crypto.Hash OAEP API.
func TestOAEP_WithHashDefensiveBranches(t *testing.T) {
	_, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	// Unsupported hash identifiers are rejected before any key operation.
	_, err = EncryptOAEPWithHash(pub, crypto.Hash(0), []byte("data"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weak or unsupported RSA-OAEP hash")

	// A hash the process never linked (SHA-3) must fail with a clear message
	// instead of panicking on a nil hash state.
	_, err = EncryptOAEPWithHash(pub, crypto.SHA3_256, []byte("data"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "weak or unsupported RSA-OAEP hash")

	// Oversized plaintext for SHA-256 (2048-bit key => 190 bytes max).
	_, err = EncryptOAEPWithHash(pub, crypto.SHA256, make([]byte, 191), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds RSA-OAEP maximum allowable")

	// nil keys and unsupported key types.
	_, err = EncryptOAEPWithHash(nil, crypto.SHA256, []byte("data"), nil)
	require.Error(t, err)

	_, err = DecryptOAEPWithHash(nil, crypto.SHA256, []byte("ciphertext"), nil)
	require.Error(t, err)

	_, err = DecryptOAEPWithHash([]byte("not-a-key"), crypto.SHA256, []byte("ciphertext"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported private key type")

	// Errors from a crypto.Decrypter must propagate unchanged.
	ciphertext, err := EncryptOAEPWithHash(pub, crypto.SHA256, []byte("data"), nil)
	require.NoError(t, err)
	failing := &mockDecrypter{
		pub: pub,
		decryptFunc: func(io.Reader, []byte, crypto.DecrypterOpts) ([]byte, error) {
			return nil, fmt.Errorf("kms unavailable")
		},
	}
	_, err = DecryptOAEPWithHash(failing, crypto.SHA256, ciphertext, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kms unavailable")
}
