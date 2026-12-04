package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rawDigestHasher returns a raw digest, which may legitimately begin with '$' (0x24).
type rawDigestHasher struct{ digest []byte }

func (h *rawDigestHasher) Hash([]byte) ([]byte, error) {
	return append([]byte(nil), h.digest...), nil
}

func (h *rawDigestHasher) Verify(_, hash []byte) (bool, error) {
	return bytes.Equal(h.digest, hash), nil
}

// formattedFakeHasher returns a PHC-like self-describing string.
type formattedFakeHasher struct{ encoded string }

func (h *formattedFakeHasher) Hash([]byte) ([]byte, error) { return []byte(h.encoded), nil }

func (h *formattedFakeHasher) Verify(_, hash []byte) (bool, error) {
	return string(hash) == h.encoded, nil
}

func (h *formattedFakeHasher) HashIsFormatted() bool { return true }

func TestHashStringAuto_DoesNotMistakeDollarDigestForPHC(t *testing.T) {
	digest := []byte{0x24, 0x41, 0x42, 0x43} // starts with '$'
	h := &rawDigestHasher{digest: digest}

	encoded, err := HashStringAuto(h, "payload")
	require.NoError(t, err)
	assert.Equal(t, base64.StdEncoding.EncodeToString(digest), encoded)
	assert.NotEqual(t, string(digest), encoded)

	valid, err := VerifyStringAuto(h, "payload", encoded)
	require.NoError(t, err)
	assert.True(t, valid)
}

func TestHashStringAuto_KeepsFormattedOutput(t *testing.T) {
	h := &formattedFakeHasher{encoded: "$fake$v=1$salt$hash"}

	encoded, err := HashStringAuto(h, "payload")
	require.NoError(t, err)
	assert.Equal(t, "$fake$v=1$salt$hash", encoded)

	valid, err := VerifyStringAuto(h, "payload", encoded)
	require.NoError(t, err)
	assert.True(t, valid)
}

func TestDecodeBase64Any_Variants(t *testing.T) {
	payload := []byte("hello base64")
	encoders := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encoders {
		decoded, err := DecodeBase64(enc.EncodeToString(payload))
		require.NoError(t, err)
		assert.Equal(t, payload, decoded)
	}

	// Surrounding whitespace is tolerated.
	decoded, err := DecodeBase64("  " + base64.StdEncoding.EncodeToString(payload) + "\n")
	require.NoError(t, err)
	assert.Equal(t, payload, decoded)

	_, err = DecodeBase64("")
	require.Error(t, err)
	_, err = DecodeBase64("not base64!!")
	require.Error(t, err)
}

func TestIsValidBase64_TrimsWhitespace(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("payload"))
	assert.True(t, IsValidBase64(" "+encoded+"\n"))
	assert.False(t, IsValidBase64(""))
	assert.False(t, IsValidBase64("!!"))
}

func TestHMACHasherZero_ClearsKey(t *testing.T) {
	h, err := NewHMACHasher([]byte("0123456789abcdef0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)
	require.NotEmpty(t, h.key)

	h.Zero()
	assert.Nil(t, h.key)
	// Zero must be idempotent.
	h.Zero()
}

func TestGenerateECDSAKeyPair_RejectsP224(t *testing.T) {
	_, _, err := GenerateECDSAKeyPair(elliptic.P224())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported ECDSA curve")
}

func TestArgon2idHasherZeroValue_ReturnsError(t *testing.T) {
	var h Argon2idHasher
	_, err := h.Hash([]byte("password"))
	require.Error(t, err)
	assert.NotPanics(t, func() { _, _ = h.Hash([]byte("password")) })
}

func TestKeyManagerValidate(t *testing.T) {
	require.NoError(t, NewKeyManager().Validate())
	require.NoError(t, (&KeyManager{}).Validate())

	km, err := NewKeyManagerWithArgon2Params(16, MinArgon2Memory, MinArgon2Time, MinArgon2Threads, 32)
	require.NoError(t, err)
	require.NoError(t, km.Validate())

	// N must be a power of two; the constructor validates eagerly.
	_, err = NewKeyManagerWithParams(16, 3, 8, 1, 32)
	require.Error(t, err)

	// Validate still catches a manager assembled as a struct literal.
	require.Error(t, (&KeyManager{n: 3}).Validate())

	var nilKM *KeyManager
	require.Error(t, nilKM.Validate())
}

func TestValidateRSAKeySize(t *testing.T) {
	_, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)
	require.NoError(t, ValidateRSAKeySize(pub))
	require.Error(t, ValidateRSAKeySize(nil))

	weak := &rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), 1024)}
	require.Error(t, ValidateRSAKeySize(weak))
}

func TestRSAVerify_PropagatesConfigurationErrors(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)
	digest := sha256.Sum256([]byte("message"))

	// A key below MinRSABits is a configuration error, not a signature mismatch:
	// verification helpers must surface it instead of returning (false, nil).
	weakPub := &rsa.PublicKey{N: new(big.Int).Lsh(big.NewInt(1), 1024)}
	_, err = VerifyPKCS1v15(weakPub, crypto.SHA256, digest[:], []byte("sig"))
	require.Error(t, err)
	_, err = VerifyPSS(weakPub, crypto.SHA256, digest[:], []byte("sig"), nil)
	require.Error(t, err)

	sig, err := SignPKCS1v15(priv, crypto.SHA256, digest[:])
	require.NoError(t, err)
	valid, err := VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
	require.NoError(t, err)
	assert.True(t, valid)

	sig[0] ^= 0x01
	valid, err = VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
	require.NoError(t, err)
	assert.False(t, valid)
}

func TestEd25519_InvalidKeyLengthsReturnErrors(t *testing.T) {
	_, err := SignEd25519(ed25519.PrivateKey{1, 2, 3}, []byte("message"))
	require.Error(t, err)

	valid, err := VerifyEd25519(ed25519.PublicKey{1}, []byte("message"), []byte("sig"))
	require.Error(t, err)
	assert.False(t, valid)
}

func TestDecryptStream_RejectsMalformedFrameHeaders(t *testing.T) {
	fe, err := NewAESFileEncryptor([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	plaintext := bytes.Repeat([]byte("a"), FileChunkSize+100)
	stream := encryptStreamForTest(t, fe, plaintext)
	require.Greater(t, len(stream), FileHeaderSize+5)

	// isLast must be 0 or 1.
	badFlags := append([]byte(nil), stream...)
	badFlags[FileHeaderSize] = 0x02
	var out bytes.Buffer
	err = fe.DecryptStream(context.Background(), bytes.NewReader(badFlags), &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid frame flags")

	// A non-final chunk must be exactly FileChunkSize + AEAD overhead.
	badLength := append([]byte(nil), stream...)
	binary.BigEndian.PutUint32(badLength[FileHeaderSize+1:], 100)
	out.Reset()
	err = fe.DecryptStream(context.Background(), bytes.NewReader(badLength), &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "non-final chunk must be")
}

func encryptStreamForTest(t *testing.T, fe *AESFileEncryptor, plaintext []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, fe.EncryptStream(context.Background(), bytes.NewReader(plaintext), &buf))
	return buf.Bytes()
}

func TestVerifyStringAuto_PropagatesHasherErrors(t *testing.T) {
	boom := errors.New("hash backend unavailable")
	h := errorHasher{err: boom}

	_, err := VerifyStringAuto(h, "data", strings.Repeat("ab", 32))
	require.ErrorIs(t, err, boom)

	b64Digest := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xab}, 32))
	_, err = VerifyStringAuto(h, "data", b64Digest)
	require.ErrorIs(t, err, boom)

	_, err = VerifyStringAuto(h, "data", "$fake$phc")
	require.ErrorIs(t, err, boom)
}

func TestHMACHasher_RejectsEmptyKey(t *testing.T) {
	h, err := NewHMACHasherUnchecked(nil, HMACSHA256)
	require.NoError(t, err)

	_, err = h.Hash([]byte("x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty")

	_, err = h.Verify([]byte("x"), []byte("y"))
	require.Error(t, err)

	valid, err := h.VerifyHex("x", "00")
	require.Error(t, err)
	assert.False(t, valid)

	// A zeroed hasher must fail loudly instead of MACing with an empty key.
	keyed, err := NewHMACHasher([]byte("0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)
	keyed.Zero()
	_, err = keyed.Hash([]byte("x"))
	require.Error(t, err)
}

func TestSyncDir(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syncDir(dir))

	err := syncDir(filepath.Join(dir, "missing"))
	require.Error(t, err)
	assert.False(t, isDirSyncUnsupported(err))
}

func TestFormattedHasherMarkers(t *testing.T) {
	require.True(t, mustBcryptHasher(t, 0).HashIsFormatted())
	require.True(t, NewScryptHasher().HashIsFormatted())
	require.True(t, NewArgon2idHasher().HashIsFormatted())

	_, ok := any(NewSHA256Hasher()).(FormattedHasher)
	assert.False(t, ok)
}

func TestArgon2idHasher_InvalidParams(t *testing.T) {
	cases := []struct {
		name    string
		memory  uint32
		time    uint32
		threads uint8
		keyLen  uint32
		saltLen int
	}{
		{name: "memory too small", memory: 512, time: 3, threads: 4, keyLen: 32, saltLen: 16},
		{name: "time zero", memory: 64 * 1024, time: 0, threads: 4, keyLen: 32, saltLen: 16},
		{name: "threads zero", memory: 64 * 1024, time: 3, threads: 0, keyLen: 32, saltLen: 16},
		{name: "key too short", memory: 64 * 1024, time: 3, threads: 4, keyLen: 8, saltLen: 16},
		{name: "salt too short", memory: 64 * 1024, time: 3, threads: 4, keyLen: 32, saltLen: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewArgon2idHasherWithParams(tc.memory, tc.time, tc.threads, tc.keyLen, tc.saltLen)
			require.Error(t, err)
		})
	}
}

// fakeWeakRSADecrypter exposes a deliberately weak RSA public key via Public().
type fakeWeakRSADecrypter struct{ pub *rsa.PublicKey }

func (f *fakeWeakRSADecrypter) Public() crypto.PublicKey { return f.pub }

func (f *fakeWeakRSADecrypter) Decrypt(io.Reader, []byte, crypto.DecrypterOpts) ([]byte, error) {
	return nil, errors.New("not implemented")
}

func TestDecryptOAEP_GenericDecrypterWeakKey(t *testing.T) {
	weak := &fakeWeakRSADecrypter{pub: &rsa.PublicKey{
		N: new(big.Int).Lsh(big.NewInt(1), 1024),
		E: 65537,
	}}
	_, err := DecryptOAEPWithHash(weak, crypto.SHA256, []byte("ciphertext"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too weak")
}

func TestVerifyStringAuto_DisambiguatesBase64HexAlphabet(t *testing.T) {
	// 44 Base64 characters, all from the hexadecimal alphabet, decoding to 33 bytes.
	digest, err := base64.RawStdEncoding.DecodeString(strings.Repeat("ab", 22))
	require.NoError(t, err)
	require.Len(t, digest, 33)

	encoded := base64.StdEncoding.EncodeToString(digest)
	require.Len(t, encoded, 44)
	require.True(t, isPureHex(encoded))

	h := &rawDigestHasher{digest: digest}
	valid, err := VerifyStringAuto(h, "data", encoded)
	require.NoError(t, err)
	assert.True(t, valid)
}

func TestWrapIf(t *testing.T) {
	require.NoError(t, wrapIf(nil, "ignored"))

	sentinel := errors.New("sentinel")
	err := wrapIf(sentinel, "context")
	require.ErrorIs(t, err, sentinel)
	assert.Contains(t, err.Error(), "context: sentinel")
}

func TestArgon2idHasher_ValidateParamsBranches(t *testing.T) {
	cases := []struct {
		name   string
		hasher *Argon2idHasher
	}{
		{name: "nil receiver", hasher: nil},
		{name: "memory", hasher: &Argon2idHasher{memory: 512, time: 3, threads: 4, keyLen: 32, saltLen: 16}},
		{name: "time", hasher: &Argon2idHasher{memory: 64 * 1024, time: 0, threads: 4, keyLen: 32, saltLen: 16}},
		{name: "threads", hasher: &Argon2idHasher{memory: 64 * 1024, time: 3, threads: 0, keyLen: 32, saltLen: 16}},
		{name: "keyLen", hasher: &Argon2idHasher{memory: 64 * 1024, time: 3, threads: 4, keyLen: 8, saltLen: 16}},
		{name: "saltLen", hasher: &Argon2idHasher{memory: 64 * 1024, time: 3, threads: 4, keyLen: 32, saltLen: 4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.hasher.Hash([]byte("x"))
			require.Error(t, err)
		})
	}
}
