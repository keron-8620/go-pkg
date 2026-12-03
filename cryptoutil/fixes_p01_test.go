package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

// TestBcryptCostCeilingEnforced covers the CPU-DoS fix: a stored hash with a
// cost above MaxBcryptCost must be rejected without running the KDF.
func TestBcryptCostCeilingEnforced(t *testing.T) {
	h := NewBcryptHasher(bcryptDefaultCostForTest)

	// Hash-time: a configured cost above the ceiling is rejected up front.
	if _, err := NewBcryptHasher(MaxBcryptCost + 1).Hash([]byte("secret")); !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("Hash with cost %d: want ErrInvalidParameter, got %v", MaxBcryptCost+1, err)
	}

	// Verify-time: take a genuine hash and relabel its embedded cost as 31.
	stored, err := h.HashString("secret")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	legacy := strings.Replace(stored, "$2a$10$", "$2a$31$", 1)
	legacy = strings.Replace(legacy, "$2b$10$", "$2b$31$", 1)
	legacy = strings.Replace(legacy, "$2y$10$", "$2y$31$", 1)
	ok, err := h.VerifyString("secret", legacy)
	if ok {
		t.Fatal("VerifyString accepted a bcrypt hash with cost 31")
	}
	if !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("VerifyString: want ErrInvalidParameter, got %v", err)
	}
	if !strings.Contains(err.Error(), "exceeds maximum") {
		t.Fatalf("VerifyString: error should mention the ceiling, got %v", err)
	}
}

// TestShortCiphertextSentinel covers the sentinel-classification fix: short AEAD
// inputs must be classifiable with errors.Is rather than a bare error.
func TestShortCiphertextSentinel(t *testing.T) {
	gcm, err := NewAESGCMCipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewAESGCMCipher: %v", err)
	}
	if _, err := gcm.Decrypt([]byte("too-short")); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("AES-GCM short ciphertext: want ErrInvalidCiphertext, got %v", err)
	}

	x, err := NewXChaCha20Poly1305Cipher(make([]byte, 32))
	if err != nil {
		t.Fatalf("NewXChaCha20Poly1305Cipher: %v", err)
	}
	if _, err := x.Decrypt([]byte("too-short")); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("XChaCha short ciphertext: want ErrInvalidCiphertext, got %v", err)
	}
}

// TestValidateSignatureHashPolicy covers the weak-hash rejection policy.
func TestValidateSignatureHashPolicy(t *testing.T) {
	weak := []crypto.Hash{crypto.MD5, crypto.SHA1, crypto.RIPEMD160}
	for _, id := range weak {
		if err := ValidateSignatureHash(id); err == nil {
			t.Fatalf("ValidateSignatureHash(%v): want error, got nil", id)
		}
	}
	for _, id := range []crypto.Hash{crypto.SHA224, crypto.SHA256, crypto.SHA384, crypto.SHA512} {
		if err := ValidateSignatureHash(id); err != nil {
			t.Fatalf("ValidateSignatureHash(%v): unexpected error: %v", id, err)
		}
	}
}

// TestRSAWeakHashRejected ensures the RSA sign/verify helpers refuse SHA-1 and MD5
// instead of silently producing signatures with a broken digest.
func TestRSAWeakHashRejected(t *testing.T) {
	priv, _, err := GenerateRSAKeyPair(2048)
	if err != nil {
		t.Fatalf("GenerateRSAKeyPair: %v", err)
	}
	sha1Digest := sha1.Sum([]byte("message"))
	sha256Digest := sha256.Sum256([]byte("message"))

	if _, err := SignPKCS1v15(priv, crypto.SHA1, sha1Digest[:]); !strings.Contains(errString(err), "weak or unsupported signature hash") {
		t.Fatalf("SignPKCS1v15(SHA1): want weak-hash error, got %v", err)
	}
	if _, err := SignPSS(priv, crypto.MD5, sha256Digest[:], nil); err == nil {
		t.Fatal("SignPSS(MD5): want error, got nil")
	}
	if _, err := Sign(priv, crypto.SHA1, sha1Digest[:], nil); err == nil {
		t.Fatal("Sign(SHA1): want error, got nil")
	}

	// SHA-256 must keep working end to end.
	sig, err := SignPKCS1v15(priv, crypto.SHA256, sha256Digest[:])
	if err != nil {
		t.Fatalf("SignPKCS1v15(SHA256): %v", err)
	}
	ok, err := VerifyPKCS1v15(&priv.PublicKey, crypto.SHA256, sha256Digest[:], sig)
	if err != nil || !ok {
		t.Fatalf("VerifyPKCS1v15(SHA256): ok=%v err=%v", ok, err)
	}
}

// TestEd25519SkipsHashPolicy ensures the hash policy does not break Ed25519, whose
// callers legitimately pass crypto.Hash(0).
func TestEd25519SkipsHashPolicy(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	msg := []byte("message")
	sig, err := Sign(priv, crypto.Hash(0), msg, nil)
	if err != nil {
		t.Fatalf("Sign(Ed25519): %v", err)
	}
	ok, err := VerifySignature(pub, crypto.Hash(0), msg, sig, nil)
	if err != nil || !ok {
		t.Fatalf("VerifySignature(Ed25519): ok=%v err=%v", ok, err)
	}
}

// TestECDSASignHashPolicy ensures ECDSA signing also validates the hash selector.
func TestECDSASignHashPolicy(t *testing.T) {
	priv, _, err := GenerateECDSAKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateECDSAKeyPair: %v", err)
	}
	sha1Digest := sha1.Sum([]byte("message"))
	if _, err := Sign(priv, crypto.SHA1, sha1Digest[:], nil); err == nil {
		t.Fatal("Sign(ECDSA, SHA1): want error, got nil")
	}
	sha256Digest := sha256.Sum256([]byte("message"))
	if _, err := Sign(priv, crypto.SHA256, sha256Digest[:], nil); err != nil {
		t.Fatalf("Sign(ECDSA, SHA256): %v", err)
	}
}

const bcryptDefaultCostForTest = 10

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestFileVersionHeaderBinding verifies the on-disk format authenticates the
// stream header: header mutations must fail decryption even when the attacker
// knows the master key.
func TestFileVersionHeaderBinding(t *testing.T) {
	ctx := context.Background()
	if FileVersion != 0x01 {
		t.Fatalf("FileVersion = %d, want 0x01", FileVersion)
	}
	if FileHeaderSize != 50 {
		t.Fatalf("FileHeaderSize = %d, want 50", FileHeaderSize)
	}
	key := mustRandomBytes(t, 32)
	enc, err := NewAESFileEncryptor(key)
	if err != nil {
		t.Fatalf("NewAESFileEncryptor: %v", err)
	}

	plaintext := []byte("header binding must authenticate magic, flags, key ID, salt and base nonce")
	var buf bytes.Buffer
	if err := enc.EncryptStream(ctx, bytes.NewReader(plaintext), &buf); err != nil {
		t.Fatalf("EncryptStream: %v", err)
	}
	ciphertext := buf.Bytes()
	if got := ciphertext[4]; got != FileVersion {
		t.Fatalf("stream version = %d, want %d", got, FileVersion)
	}

	// Round trip with the same encryptor.
	var out bytes.Buffer
	if err := enc.DecryptStream(ctx, bytes.NewReader(ciphertext), &out); err != nil {
		t.Fatalf("DecryptStream: %v", err)
	}
	if !bytes.Equal(out.Bytes(), plaintext) {
		t.Fatal("round-trip plaintext mismatch")
	}

	for _, tc := range []struct {
		name   string
		mutate func([]byte)
		want   error
	}{
		{"magic", func(b []byte) { b[0] ^= 0xFF }, ErrInvalidCiphertext},
		{"version", func(b []byte) { b[4] = 0x02 }, ErrUnsupportedFormat},
		{"flags", func(b []byte) { b[fileHeaderFlagsOffset] = 0x01 }, ErrInvalidCiphertext},
		{"key id", func(b []byte) { b[fileHeaderKeyIDOffset] ^= 0x01 }, ErrInvalidCiphertext},
		{"salt", func(b []byte) { b[fileHeaderSaltOffset] ^= 0x01 }, ErrInvalidCiphertext},
		{"base nonce", func(b []byte) { b[fileHeaderNonceOffset] ^= 0x01 }, ErrInvalidCiphertext},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tampered := append([]byte(nil), ciphertext...)
			tc.mutate(tampered)
			var dst bytes.Buffer
			err := enc.DecryptStream(ctx, bytes.NewReader(tampered), &dst)
			if !errors.Is(err, tc.want) {
				t.Fatalf("DecryptStream after %s tamper: got %v, want %v", tc.name, err, tc.want)
			}
		})
	}
}

// mustRandomBytes returns n cryptographically random bytes or fails the test.
func mustRandomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b, err := GenerateRandomBytes(n)
	if err != nil {
		t.Fatalf("GenerateRandomBytes: %v", err)
	}
	return b
}

func TestFileVersionHeaderSpliceRejected(t *testing.T) {
	ctx := context.Background()
	key := mustRandomBytes(t, 32)
	enc, err := NewAESFileEncryptor(key)
	if err != nil {
		t.Fatalf("NewAESFileEncryptor: %v", err)
	}

	var a, b bytes.Buffer
	if err := enc.EncryptStream(ctx, bytes.NewReader([]byte("stream A")), &a); err != nil {
		t.Fatalf("encrypt A: %v", err)
	}
	if err := enc.EncryptStream(ctx, bytes.NewReader([]byte("stream B")), &b); err != nil {
		t.Fatalf("encrypt B: %v", err)
	}
	if a.Len() <= FileHeaderSize || b.Len() <= FileHeaderSize {
		t.Fatal("unexpected short ciphertext")
	}

	// Splice B's authenticated header onto A's frames: the derived subkey and the
	// AAD prefix both change, so authentication must fail.
	spliced := append(append([]byte{}, b.Bytes()[:FileHeaderSize]...), a.Bytes()[FileHeaderSize:]...)
	var out bytes.Buffer
	if err := enc.DecryptStream(ctx, bytes.NewReader(spliced), &out); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("spliced header: got %v, want ErrInvalidCiphertext", err)
	}

	// Sanity: the untouched streams still decrypt.
	out.Reset()
	if err := enc.DecryptStream(ctx, bytes.NewReader(a.Bytes()), &out); err != nil {
		t.Fatalf("decrypt A: %v", err)
	}
	if out.String() != "stream A" {
		t.Fatalf("decrypt A = %q", out.String())
	}
}
