package cryptoutil

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// opaqueSigner exercises the crypto.Signer branch of ExtractPublicKey.
type opaqueSigner struct{ pub crypto.PublicKey }

func (s opaqueSigner) Public() crypto.PublicKey { return s.pub }

func (s opaqueSigner) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, nil
}

// TestExtractPublicKey_Signers covers every supported private-key shape.
func TestExtractPublicKey_Signers(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pub, err := ExtractPublicKey(rsaKey)
	require.NoError(t, err)
	assert.Equal(t, &rsaKey.PublicKey, pub)

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	pub, err = ExtractPublicKey(ecKey)
	require.NoError(t, err)
	assert.Equal(t, &ecKey.PublicKey, pub)

	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pub, err = ExtractPublicKey(edPriv)
	require.NoError(t, err)
	assert.Equal(t, edPub, pub)

	pub, err = ExtractPublicKey(opaqueSigner{pub: edPub})
	require.NoError(t, err)
	assert.Equal(t, edPub, pub)

	_, err = ExtractPublicKey(edPub)
	assert.Error(t, err)
}

// TestKDF_SentinelClassifications pins the kdf.go error taxonomy.
func TestKDF_SentinelClassifications(t *testing.T) {
	_, err := HKDF(nil, []byte("secret"), nil, nil, 32)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = HKDF(sha256.New, []byte("secret"), nil, nil, 0)
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	_, err = HKDF(sha256.New, []byte("secret"), nil, nil, 255*sha256.Size+1)
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	_, err = HKDFExpand(sha256.New, []byte("short"), nil, 32)
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	_, err = HKDFExtract(nil, []byte("secret"), nil)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	km := NewKeyManager()
	_, err = km.DeriveSubkeyHKDF(nil, nil, nil, 0)
	assert.ErrorIs(t, err, ErrEmptyKey)

	_, err = km.DeriveSubkeyHKDF([]byte("master-key"), nil, nil, 1)
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	_, err = (&KeyManager{keyLen: 1}).GenerateRandomKey()
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	randKey, err := GenerateRandomKeyWithSize(16)
	require.NoError(t, err)
	assert.Len(t, randKey, 16)

	_, err = DeriveKeyArgon2id([]byte("password"), nil, 1024, 1, 1, 32)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	salt := []byte("0123456789abcdef")
	_, err = DeriveKeyArgon2id([]byte("password"), salt, 512, 1, 1, 32)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = DeriveKeyArgon2id([]byte("password"), salt, 1024, 1, 1, 8)
	assert.ErrorIs(t, err, ErrInvalidKeySize)

	_, err = km.DeriveKeyFromBytes([]byte("password"), nil)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = km.DeriveKeyArgon2idFromBytes([]byte("password"), nil)
	assert.ErrorIs(t, err, ErrInvalidParameter)

	_, err = km.DeriveKeyArgon2idFromBytes([]byte("password"), []byte("salt"))
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestArgon2ParamsSentinel covers KeyManager argument validation.
func TestArgon2ParamsSentinel(t *testing.T) {
	var nilKM *KeyManager
	assert.ErrorIs(t, nilKM.Validate(), ErrInvalidParameter)

	cases := []struct {
		name    string
		saltLen int
		memory  uint32
		time    uint32
		threads uint8
		keyLen  int
		want    error
	}{
		{"memory", 8, 100, 1, 1, 32, ErrInvalidParameter},
		{"iterations", 8, 1024, 100, 1, 32, ErrInvalidParameter},
		{"threads", 8, 1024, 1, 99, 32, ErrInvalidParameter},
		{"salt", 2, 1024, 1, 1, 32, ErrInvalidParameter},
		{"keyLen", 8, 1024, 1, 1, 8, ErrInvalidKeySize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewKeyManagerWithArgon2Params(tc.saltLen, tc.memory, tc.time, tc.threads, tc.keyLen)
			assert.ErrorIs(t, err, tc.want)
		})
	}

	// Derived keys with explicit salt: empty and short salts are rejected.
	km := NewKeyManager()
	_, err := km.DeriveKeyFromBytes([]byte("password"), []byte{})
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestHashFormatSentinels pins ErrInvalidHashFormat/ErrUnsupportedFormat classification.
func TestHashFormatSentinels(t *testing.T) {
	_, err := VerifyStringAuto(NewSHA256Hasher(), "data", "!!!not-a-hash!!!")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = (&SHA256Hasher{}).VerifyHex("data", "zz")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = (&SHA512Hasher{}).VerifyBase64("data", "***")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	hmacHasher, err := NewHMACHasher([]byte("0123456789abcdef0123456789abcdef"), HMACSHA256)
	require.NoError(t, err)
	_, err = hmacHasher.VerifyHex("data", "zz")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = mustBcryptHasher(t, 0).VerifyString("password", "not-a-bcrypt-hash")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = NewScryptHasher().VerifyString("password", "$scrypt$ln=15,r=8,p=1$bad!salt$aGFzaA")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = NewScryptHasher().VerifyString("password", "$scrypt$bad")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = NewArgon2idHasher().VerifyString("password", "$argon2id$v=19$m=19456,t=2,p=1$!!!$aGFzaA")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	_, err = NewArgon2idHasher().VerifyString("password", "no-prefix")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)

	saltB64 := base64.StdEncoding.EncodeToString(make([]byte, 16))
	hashB64 := base64.StdEncoding.EncodeToString(make([]byte, 32))
	_, err = NewArgon2idHasher().VerifyString("password", "$argon2id$v=16$m=19456,t=2,p=1$"+saltB64+"$"+hashB64)
	assert.ErrorIs(t, err, ErrUnsupportedFormat)

	_, err = NewArgon2idHasher().VerifyString("password", "$argon2id$v=19$m=100,t=2,p=1$"+saltB64+"$"+hashB64)
	assert.ErrorIs(t, err, ErrInvalidParameter)
}

// TestWrapSentinel covers the pass-through, labelled and orphan-message paths.
func TestWrapSentinel(t *testing.T) {
	assert.NoError(t, wrapSentinel(nil, ErrInvalidParameter, "never"))

	err := wrapSentinel(io.EOF, ErrInvalidHashFormat, "decode failed")
	assert.ErrorIs(t, err, ErrInvalidHashFormat)
	assert.Contains(t, err.Error(), "cryptoutil: invalid hash format")
	assert.Contains(t, err.Error(), "decode failed")
	assert.Contains(t, err.Error(), "EOF")

	// Orphan message: a module-owned failure that still carries a sentinel for
	// errors.Is without appending an underlying cause such as "EOF".
	orphan := wrapSentinel(io.EOF, ErrInvalidParameter, "")
	assert.ErrorIs(t, orphan, ErrInvalidParameter)
	assert.Contains(t, orphan.Error(), "cryptoutil: invalid parameter")
}

// TestFileEncryptor_SymlinkedSource ensures symlinks to regular files are still
// accepted through the non-blocking open + fstat re-validation path.
func TestFileEncryptor_SymlinkedSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on some Windows configurations")
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "plain.txt")
	require.NoError(t, os.WriteFile(src, []byte("hello symlink"), 0600))

	link := filepath.Join(dir, "link.txt")
	require.NoError(t, os.Symlink(src, link))

	fe, err := NewAESFileEncryptor([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	enc := filepath.Join(dir, "out.enc")
	dec := filepath.Join(dir, "out.dec")
	ctx := context.Background()

	require.NoError(t, fe.EncryptFile(ctx, link, enc))
	require.NoError(t, fe.DecryptFile(ctx, enc, dec))

	got, err := os.ReadFile(dec)
	require.NoError(t, err)
	assert.Equal(t, "hello symlink", string(got))
}

// TestArgon2Params_Direct covers argon2Params branches that the constructor
// already rejects, by deriving from a hand-built KeyManager.
func TestArgon2Params_Direct(t *testing.T) {
	salt := []byte("0123456789abcdef")
	cases := map[string]*KeyManager{
		"salt":       {saltLen: 2, argon2Memory: 1024, argon2Time: 1, argon2Threads: 1, keyLen: 32},
		"memory":     {saltLen: 8, argon2Memory: 100, argon2Time: 1, argon2Threads: 1, keyLen: 32},
		"iterations": {saltLen: 8, argon2Memory: 1024, argon2Time: 100, argon2Threads: 1, keyLen: 32},
		"threads":    {saltLen: 8, argon2Memory: 1024, argon2Time: 1, argon2Threads: 99, keyLen: 32},
		"keyLen":     {saltLen: 8, argon2Memory: 1024, argon2Time: 1, argon2Threads: 1, keyLen: 8},
	}
	for name, km := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := km.DeriveKeyArgon2idFromBytes([]byte("password"), salt)
			assert.ErrorIs(t, err, ErrInvalidParameter)
		})
	}
}

// TestEncryptFile_UnreadableSource covers the open failure branch of
// openRegularSource after the stat check succeeded.
func TestEncryptFile_UnreadableSource(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits are not enforced for this user")
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "locked.txt")
	require.NoError(t, os.WriteFile(src, []byte("secret"), 0600))
	require.NoError(t, os.Chmod(src, 0o000))
	t.Cleanup(func() { _ = os.Chmod(src, 0o600) })

	fe, err := NewAESFileEncryptor([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)

	err = fe.EncryptFile(context.Background(), src, filepath.Join(dir, "out.enc"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to open source file")
}
