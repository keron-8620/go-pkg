package cryptoutil

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- test doubles -------------------------------------------------------

type errorCipher struct{ err error }

func (c errorCipher) Encrypt([]byte) ([]byte, error) { return nil, c.err }
func (c errorCipher) Decrypt([]byte) ([]byte, error) { return nil, c.err }

type errorHasher struct{ err error }

func (h errorHasher) Hash([]byte) ([]byte, error)         { return nil, h.err }
func (h errorHasher) Verify([]byte, []byte) (bool, error) { return false, h.err }

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// headerThenErrorReader yields data, then returns err instead of io.EOF.
type headerThenErrorReader struct {
	data []byte
	err  error
}

func (r *headerThenErrorReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	return 0, r.err
}

// failAfterWriter accepts at most allow bytes, then fails.
type failAfterWriter struct {
	allow int
	err   error
	buf   bytes.Buffer
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.allow <= 0 {
		return 0, w.err
	}
	n := len(p)
	if n > w.allow {
		n = w.allow
	}
	w.buf.Write(p[:n])
	w.allow -= n
	if n < len(p) {
		return n, w.err
	}
	return n, nil
}

func encodeFrame(isLast byte, chunkLen uint32, payload []byte) []byte {
	frame := make([]byte, 5+len(payload))
	frame[0] = isLast
	binary.BigEndian.PutUint32(frame[1:5], chunkLen)
	copy(frame[5:], payload)
	return frame
}

// ---- utils --------------------------------------------------------------

func TestUtils_ErrorPaths(t *testing.T) {
	_, err := GenerateRandomBytes(-1)
	require.Error(t, err)
	_, err = GenerateRandomString(-1)
	require.Error(t, err)
	_, err = GenerateRandomHex(-1)
	require.Error(t, err)
	_, err = GenerateRandomAlphanumeric(-1)
	require.Error(t, err)

	s, err := GenerateRandomAlphanumeric(0)
	require.NoError(t, err)
	assert.Equal(t, "", s)

	_, err = DecodeBase64("***")
	require.Error(t, err)
	_, err = DecodeHex("zz")
	require.Error(t, err)

	assert.Equal(t, "000ab", PadLeft("ab", '0', 5))
	assert.Equal(t, "ab000", PadRight("ab", '0', 5))
	assert.Equal(t, "ab", PadLeft("ab", '0', 2))
	assert.Equal(t, "abc", TruncateString("abc", 5))
	assert.Equal(t, "abc", TruncateString("abcdef", 3))
	assert.False(t, SafeEqual("a", "b"))
	assert.False(t, SafeEqualBytes([]byte("a"), []byte("b")))

	_, err = GenerateRandomInt(2, 1)
	require.Error(t, err)
	v, err := GenerateRandomInt(5, 5)
	require.NoError(t, err)
	assert.Equal(t, int64(5), v)
}

// ---- crypto helpers -----------------------------------------------------

func TestCrypto_ErrorPaths(t *testing.T) {
	boom := errors.New("boom")

	_, err := EncryptString(errorCipher{err: boom}, "x")
	require.ErrorIs(t, err, boom)
	_, err = DecryptString(errorCipher{err: boom}, "YWJj")
	require.ErrorIs(t, err, boom)

	cipher, err := NewAESGCMCipher(make([]byte, 32))
	require.NoError(t, err)
	_, err = DecryptString(cipher, "***")
	require.Error(t, err)
	shortCT := EncodeBase64(make([]byte, 5))
	_, err = DecryptString(cipher, shortCT)
	require.Error(t, err)

	h := NewSHA256Hasher()
	_, err = HashString(errorHasher{err: boom}, "x")
	require.ErrorIs(t, err, boom)
	_, err = HashHex(errorHasher{err: boom}, "x")
	require.ErrorIs(t, err, boom)
	_, err = HashBase64(errorHasher{err: boom}, "x")
	require.ErrorIs(t, err, boom)

	enc, err := h.HashBase64("data")
	require.NoError(t, err)
	ok, err := VerifyString(h, "other", enc)
	require.NoError(t, err)
	assert.False(t, ok)

	_, err = h.VerifyHex("x", "zz")
	require.Error(t, err)
	_, err = h.VerifyBase64("x", "!!!")
	require.Error(t, err)

	ok, err = h.Verify([]byte("a"), []byte("b"))
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestAESGCM_ErrorPaths(t *testing.T) {
	_, err := NewAESGCMCipher(make([]byte, 15))
	require.Error(t, err)
	_, err = NewAESGCMCipher(nil)
	require.Error(t, err)

	c, err := NewAESGCMCipher(make([]byte, 32))
	require.NoError(t, err)
	_, err = c.Decrypt([]byte{1, 2, 3})
	require.Error(t, err)

	ct, err := c.EncryptWithAAD([]byte("msg"), []byte("aad"))
	require.NoError(t, err)
	_, err = c.DecryptWithAAD(ct, []byte("wrong-aad"))
	require.Error(t, err)

	_, err = c.DecryptString("***")
	require.Error(t, err)
	enc, err := c.EncryptString("round-trip")
	require.NoError(t, err)
	plain, err := c.DecryptString(enc)
	require.NoError(t, err)
	assert.Equal(t, "round-trip", plain)
}

func TestXChaCha_ErrorPaths(t *testing.T) {
	_, err := NewXChaCha20Poly1305Cipher(make([]byte, 31))
	require.Error(t, err)
	c, err := NewXChaCha20Poly1305Cipher(make([]byte, 32))
	require.NoError(t, err)
	_, err = c.DecryptWithAAD(make([]byte, 10), nil)
	require.Error(t, err)
	_, err = c.DecryptString("***")
	require.Error(t, err)
	enc, err := c.EncryptString("round-trip")
	require.NoError(t, err)
	plain, err := c.DecryptString(enc)
	require.NoError(t, err)
	assert.Equal(t, "round-trip", plain)
}

// ---- kdf / hashers ------------------------------------------------------

func TestHKDF_ErrorPaths(t *testing.T) {
	_, err := HKDF(nil, nil, nil, nil, 16)
	require.Error(t, err)
	_, err = HKDF(sha256.New, []byte("secret"), nil, nil, 0)
	require.Error(t, err)
	_, err = HKDF(sha256.New, []byte("secret"), nil, nil, 255*32+1)
	require.Error(t, err)

	_, err = HKDFExtract(nil, nil, nil)
	require.Error(t, err)

	_, err = HKDFExpand(sha256.New, make([]byte, 16), nil, 32) // PRK shorter than hash size
	require.Error(t, err)
	_, err = HKDFExpand(sha256.New, make([]byte, 32), nil, 0)
	require.Error(t, err)
	_, err = HKDFExpand(sha256.New, make([]byte, 32), nil, 255*32+1)
	require.Error(t, err)

	out, err := HKDFExpandSHA256(make([]byte, 32), []byte("info"), 16)
	require.NoError(t, err)
	assert.Len(t, out, 16)
	out, err = HKDFSHA512([]byte("secret"), nil, nil, 64)
	require.NoError(t, err)
	assert.Len(t, out, 64)

	_, err = DeriveSubkeyHKDF(nil, nil, nil, 32)
	require.Error(t, err)
	out, err = DeriveSubkeyHKDF([]byte("master"), nil, nil, -1)
	require.NoError(t, err)
	assert.Len(t, out, 32)
}

func TestHMAC_ErrorPaths(t *testing.T) {
	_, err := NewHMACHasher(make([]byte, 32), "hmac-md5")
	require.Error(t, err)
	_, err = NewHMACHasherUnchecked(make([]byte, 32), "hmac-md5")
	require.Error(t, err)

	var zero HMACHasher
	_, err = zero.Hash([]byte("x"))
	require.Error(t, err)

	h, err := NewHMACHasherUnchecked(nil, "")
	require.NoError(t, err)
	_, err = h.VerifyHex("x", "zz")
	require.Error(t, err)
	_, err = h.VerifyBase64("x", "!!!")
	require.Error(t, err)
	ok, err := h.VerifyString("x", "00")
	require.NoError(t, err)
	assert.False(t, ok)

	_, err = GenerateHMAC("x", make([]byte, 32), "bad-type")
	require.Error(t, err)
	_, err = VerifyHMAC("x", "00", make([]byte, 32), "bad-type")
	require.Error(t, err)
}

func TestSHA512Hasher_ErrorPaths(t *testing.T) {
	h := NewSHA512Hasher()
	_, err := h.VerifyHex("x", "zz")
	require.Error(t, err)
	_, err = h.VerifyBase64("x", "!!!")
	require.Error(t, err)
	ok, err := h.Verify([]byte("a"), []byte("b"))
	require.NoError(t, err)
	assert.False(t, ok)
}

// ---- password / bcrypt / scrypt / argon2 --------------------------------

func TestPassword_ErrorPaths(t *testing.T) {
	_, err := GeneratePassword(11)
	require.Error(t, err)
	pwd, err := GeneratePassword(12)
	require.NoError(t, err)
	assert.Len(t, pwd, 12)

	_, err = randomChar("")
	require.Error(t, err)
	require.NoError(t, shuffleBytes(nil))
	require.NoError(t, shuffleBytes([]byte{1}))
}

func TestBcryptHasher_ErrorPaths(t *testing.T) {
	_, err := NewBcryptHasher(3).Hash([]byte("pw"))
	require.Error(t, err)
	_, err = NewBcryptHasher(32).Hash([]byte("pw"))
	require.Error(t, err)

	var nilHasher *BcryptHasher
	_, err = nilHasher.Hash([]byte("pw"))
	require.Error(t, err)

	h := NewBcryptHasher(4)
	hash, err := h.HashString("secret")
	require.NoError(t, err)

	ok, err := h.VerifyString("secret", hash)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = h.VerifyString("wrong", hash)
	require.NoError(t, err)
	assert.False(t, ok)

	_, err = h.VerifyString("secret", "garbage")
	require.Error(t, err)
}

func TestScryptHasher_ErrorPaths(t *testing.T) {
	cases := []*ScryptHasher{
		{saltLen: 7, n: 16384, r: 8, p: 1, keyLen: 32},
		{saltLen: 16, n: 16385, r: 8, p: 1, keyLen: 32},
		{saltLen: 16, n: 16384, r: 17, p: 1, keyLen: 32},
		{saltLen: 16, n: 16384, r: 8, p: 17, keyLen: 32},
		{saltLen: 16, n: 16384, r: 8, p: 1, keyLen: 8},
		{saltLen: 16, n: 1 << 20, r: 8, p: 1, keyLen: 32},
	}
	for i, h := range cases {
		_, err := h.Hash([]byte("data"))
		require.Errorf(t, err, "case %d", i)
	}

	var nilHasher *ScryptHasher
	_, err := nilHasher.Hash([]byte("data"))
	require.Error(t, err)

	h, err := NewScryptHasherWithParams(16, 16384, 8, 1, 32).HashString("data")
	require.NoError(t, err)
	assert.NotEmpty(t, h)
}

func TestArgon2idHasher_ConstructorErrors(t *testing.T) {
	cases := []struct {
		memory, time uint32
		threads      uint8
		keyLen       uint32
		saltLen      int
	}{
		{1, 3, 4, 32, 16},
		{64 * 1024, 0, 4, 32, 16},
		{64 * 1024, 3, 0, 32, 16},
		{64 * 1024, 3, 4, 8, 16},
		{64 * 1024, 3, 4, 32, 4},
	}
	for i, c := range cases {
		_, err := NewArgon2idHasherWithParams(c.memory, c.time, c.threads, c.keyLen, c.saltLen)
		require.Errorf(t, err, "case %d", i)
	}
	if _, err := NewArgon2idHasherWithParams(64*1024, 3, 4, 32, 16); err != nil {
		t.Fatalf("valid params must succeed: %v", err)
	}
}

// ---- key manager --------------------------------------------------------

func TestKeyManager_ValidationErrorPaths(t *testing.T) {
	_, err := NewKeyManagerWithArgon2Params(7, 64*1024, 3, 4, 32)
	require.Error(t, err)
	_, err = NewKeyManagerWithArgon2Params(16, 1, 3, 4, 32)
	require.Error(t, err)
	_, err = NewKeyManagerWithArgon2Params(16, 64*1024, 0, 4, 32)
	require.Error(t, err)
	_, err = NewKeyManagerWithArgon2Params(16, 64*1024, 3, 0, 32)
	require.Error(t, err)
	_, err = NewKeyManagerWithArgon2Params(16, 64*1024, 3, 4, 8)
	require.Error(t, err)

	badScrypt := []*KeyManager{
		NewKeyManagerWithParams(7, 16384, 8, 1, 32),
		NewKeyManagerWithParams(16, 16385, 8, 1, 32),
		NewKeyManagerWithParams(16, 16384, 17, 1, 32),
		NewKeyManagerWithParams(16, 16384, 8, 17, 32),
		NewKeyManagerWithParams(16, 16384, 8, 1, 8),
	}
	for i, km := range badScrypt {
		_, err := km.DeriveKeyFromBytes([]byte("pwd"), nil)
		require.Errorf(t, err, "case %d", i)
	}
	_, err = NewKeyManagerWithParams(16, 16384, 8, 1, 8).GenerateRandomKey()
	require.Error(t, err)

	badArgon2 := &KeyManager{saltLen: 16, argon2Memory: 1, argon2Time: 3, argon2Threads: 4, keyLen: 32}
	_, err = badArgon2.DeriveKeyArgon2idFromBytes([]byte("pwd"), nil)
	require.Error(t, err)

	var nilKM *KeyManager
	_, err = nilKM.DeriveKeyFromBytes([]byte("pwd"), nil)
	require.Error(t, err)
	_, err = nilKM.DeriveSubkeyHKDF([]byte("master"), nil, nil, 4)
	require.Error(t, err)

	_, err = DeriveKeyArgon2id([]byte("pwd"), nil, 1, 3, 4, 32)
	require.Error(t, err)
	_, err = DeriveKeyArgon2id([]byte("pwd"), make([]byte, 16), 64*1024, 0, 4, 32)
	require.Error(t, err)
	_, err = DeriveKeyArgon2id([]byte("pwd"), make([]byte, 16), 64*1024, 3, 0, 32)
	require.Error(t, err)
	_, err = DeriveKeyArgon2id([]byte("pwd"), make([]byte, 16), 64*1024, 3, 4, 8)
	require.Error(t, err)
	_, err = DeriveKeyArgon2id([]byte("pwd"), nil, 64*1024, 3, 4, 32)
	require.Error(t, err)
}

// ---- streaming file format ---------------------------------------------

func TestFileEncryptor_MalformedStreams(t *testing.T) {
	fe := newTestEncryptor(t)
	var enc bytes.Buffer
	require.NoError(t, fe.EncryptStream(context.Background(), bytes.NewReader([]byte("hello world")), &enc))
	valid := append([]byte(nil), enc.Bytes()...)
	header := append([]byte(nil), valid[:FileHeaderSizeV2]...)

	zeroFE := &AESFileEncryptor{}
	v1Header := append([]byte(FileMagic), FileVersionV1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	v2Header := append([]byte(FileMagic), FileVersionV2)
	v2Header = append(v2Header, make([]byte, 28)...)

	cases := []struct {
		name   string
		fe     *AESFileEncryptor
		src    []byte
		errMsg string
	}{
		{"empty", fe, nil, "failed to read stream header"},
		{"bad magic", fe, []byte("XXXX\x02"), "invalid file header"},
		{"unknown version", fe, []byte(FileMagic + "\x09"), "unsupported file version"},
		{"v1 header truncated", fe, []byte(FileMagic + "\x01\x00\x00"), "failed to read stream header base nonce"},
		{"v1 without aead", zeroFE, v1Header, "cannot decrypt v1 stream"},
		{"v2 header truncated", fe, []byte(FileMagic + "\x02\x00\x00"), "failed to read stream header salt and nonce"},
		{"v2 without master key", zeroFE, v2Header, "cannot decrypt v2 envelope stream"},
		{"truncated before frame", fe, header, "stream ended prematurely"},
		{"oversized frame", fe, append(append([]byte(nil), header...), encodeFrame(0, 65553, nil)...), "invalid frame length"},
		{"truncated payload", fe, append(append([]byte(nil), header...), encodeFrame(0, 32, []byte{1, 2, 3})...), "failed to read encrypted frame payload"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.fe.DecryptStream(context.Background(), bytes.NewReader(tc.src), io.Discard)
			require.ErrorContains(t, err, tc.errMsg)
		})
	}

	tampered := append([]byte(nil), valid...)
	tampered[len(tampered)-1] ^= 0xff
	err := fe.DecryptStream(context.Background(), bytes.NewReader(tampered), io.Discard)
	require.ErrorContains(t, err, "failed to authenticate or decrypt chunk")

	err = fe.DecryptStream(context.Background(), bytes.NewReader(valid), failingWriter{err: errors.New("write boom")})
	require.ErrorContains(t, err, "failed to write decrypted data")

	err = fe.DecryptStream(context.Background(), &headerThenErrorReader{data: append([]byte(nil), header...), err: errors.New("read boom")}, io.Discard)
	require.ErrorContains(t, err, "failed to read frame header")

	err = fe.DecryptStream(context.Background(), &headerThenErrorReader{data: append([]byte(nil), valid...), err: errors.New("read boom")}, io.Discard)
	require.ErrorContains(t, err, "failed to check trailing data")
}

func TestEncryptStream_ErrorPaths(t *testing.T) {
	fe := newTestEncryptor(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := fe.EncryptStream(ctx, bytes.NewReader([]byte("x")), io.Discard)
	require.ErrorIs(t, err, context.Canceled)
	err = fe.DecryptStream(ctx, bytes.NewReader(nil), io.Discard)
	require.ErrorIs(t, err, context.Canceled)

	err = fe.EncryptStream(context.Background(), failingReader{err: errors.New("read boom")}, io.Discard)
	require.ErrorContains(t, err, "failed to read source stream")

	err = fe.EncryptStream(context.Background(), bytes.NewReader([]byte("x")), failingWriter{err: errors.New("write boom")})
	require.ErrorContains(t, err, "failed to write stream header")

	failHeader := &failAfterWriter{allow: FileHeaderSizeV2, err: errors.New("write boom")}
	err = fe.EncryptStream(context.Background(), bytes.NewReader([]byte("x")), failHeader)
	require.ErrorContains(t, err, "failed to write frame header")

	failPayload := &failAfterWriter{allow: FileHeaderSizeV2 + 5, err: errors.New("write boom")}
	err = fe.EncryptStream(context.Background(), bytes.NewReader([]byte("x")), failPayload)
	require.ErrorContains(t, err, "failed to write encrypted frame")

	noMaster := &AESFileEncryptor{version: FileVersionV2}
	err = noMaster.EncryptStream(context.Background(), bytes.NewReader([]byte("x")), io.Discard)
	require.ErrorContains(t, err, "master key required for file encryption version 2")

	noAEAD := &AESFileEncryptor{version: FileVersionV1}
	err = noAEAD.EncryptStream(context.Background(), bytes.NewReader([]byte("x")), io.Discard)
	require.ErrorContains(t, err, "master AEAD cipher required for file encryption version 1")

	require.Error(t, fe.SetVersion(9))

	block, err := aes.NewCipher(make([]byte, 32))
	require.NoError(t, err)
	v1Only, err := NewAESFileEncryptor(staticBlockProvider{block: block})
	require.NoError(t, err)
	require.Error(t, v1Only.SetVersion(FileVersionV2))
	require.NoError(t, v1Only.SetVersion(FileVersionV1))
}

func TestNewAESFileEncryptor_InvalidTarget(t *testing.T) {
	_, err := NewAESFileEncryptor(42)
	require.Error(t, err)
	_, err = NewAESFileEncryptor([]byte("short"))
	require.Error(t, err)
	_, err = NewAESFileEncryptor(nil)
	require.Error(t, err)
}

func TestFileHelpers_ErrorPaths(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "missing.bin")
	dst := filepath.Join(dir, "out.bin")
	ctx := context.Background()

	fe := newTestEncryptor(t)
	require.Error(t, fe.EncryptFile(ctx, src, dst))
	require.Error(t, fe.DecryptFile(ctx, src, dst))

	require.Error(t, fe.EncryptFile(ctx, src, filepath.Join(dir, "no-such-dir", "out.bin")))

	garbage := filepath.Join(dir, "garbage.bin")
	require.NoError(t, os.WriteFile(garbage, []byte("not an encrypted stream"), 0o600))
	out := filepath.Join(dir, "plain.bin")
	require.Error(t, fe.DecryptFile(ctx, garbage, out))
	_, statErr := os.Stat(out)
	require.True(t, os.IsNotExist(statErr))

	require.Error(t, EncryptFile(ctx, []byte("bad"), garbage, dst))
	require.Error(t, DecryptFile(ctx, []byte("bad"), garbage, dst))

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, fe.EncryptFile(canceledCtx, garbage, dst))
	require.Error(t, fe.DecryptFile(canceledCtx, garbage, dst))
}
