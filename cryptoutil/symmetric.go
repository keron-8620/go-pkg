package cryptoutil

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"io"
	"sync/atomic"

	"golang.org/x/crypto/chacha20poly1305"
)

// MaxGCMEncryptionsPerKey is the invocation budget enforced by each AESGCMCipher
// instance (one instance per key; the counter is not shared between instances).
// NIST SP 800-38D Section 8.3 limits a single key to 2^32 random-96-bit-nonce
// encryptions; EncryptWithAAD fails with ErrNonceExhausted once the budget is spent.
const MaxGCMEncryptionsPerKey uint64 = 1 << 32

// AESGCMCipher implements authenticated symmetric encryption (AEAD) using AES in Galois/Counter Mode (GCM).
// Ciphertexts prepend a randomly generated nonce: [Nonce (12 bytes)][Ciphertext][Tag (16 bytes)].
//
// Cryptographic Nonce Safety & Limits (NIST SP 800-38D):
// AES-GCM employs a 96-bit (12-byte) initialization vector (nonce). Reusing a nonce with the same key
// catastrophically destroys both confidentiality and integrity (enabling polynomial MAC key recovery).
// When generating random 96-bit nonces via crypto/rand, birthday bound collision probability reaches
// unacceptable levels (~2^-32) around 2^32 invocations.
//
// NIST SP 800-38D Section 8.3 explicitly mandates that for a given key, the total number of encryption
// operations with random 96-bit nonces SHALL NOT exceed 2^32 (approx 4.29 billion messages).
// AESGCMCipher enforces this budget: each instance counts its encryptions and returns
// ErrNonceExhausted instead of silently exceeding MaxGCMEncryptionsPerKey. The counter is
// per instance, so sharing one key across multiple AESGCMCipher values (or copying a
// cipher value) gives each copy its own budget and silently violates the NIST bound
// in aggregate. Construct exactly one cipher per key, do not copy it after first use,
// and retire it when the key is rotated.
//
// Recommendations for High-Throughput & Production Deployments:
//  1. Key Rotation: Automate periodic key rotation (e.g. every 90 days or after message volume limits).
//  2. Ephemeral Subkeys: Use HKDF-SHA256 to derive distinct subkeys per session, tenant, or data partition.
//  3. Structured Nonces: If single-key throughput must exceed 2^32 messages, use deterministic counter-based
//     nonces (e.g. 32-bit instance ID + 64-bit monotonic counter) or extended-nonce algorithms (e.g. XChaCha20-Poly1305).
type AESGCMCipher struct {
	block cipher.Block
	aead  cipher.AEAD

	// uses counts encryptions performed under this key; the call that would exceed
	// limit fails with ErrNonceExhausted. limit is MaxGCMEncryptionsPerKey for
	// constructors and is only lowered by tests.
	uses  atomic.Uint64
	limit uint64
}

var (
	_ Cipher     = (*AESGCMCipher)(nil)
	_ AEADCipher = (*AESGCMCipher)(nil)
)

// UnsafeBlock returns the underlying AES block cipher, for interop and tests only.
//
// Building a cipher.AEAD from this block bypasses the nonce budget enforced by
// EncryptWithAAD: the returned primitive knows nothing about the usage counter, so a
// caller that encrypts through it must enforce the NIST 2^32 random-96-bit-nonce limit
// (and nonce uniqueness) itself. Prefer EncryptWithAAD / DecryptWithAAD.
func (a *AESGCMCipher) UnsafeBlock() cipher.Block {
	return a.block
}

// NewAESGCMCipher creates an AES-GCM cipher instance. Key size must be 16, 24, or 32 bytes.
func NewAESGCMCipher(key []byte) (*AESGCMCipher, error) {
	if err := ValidateKeySize(key, "aes"); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, wrapIf(err, "failed to create AES cipher")
	}

	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, wrapIf(err, "failed to create GCM AEAD")
	}

	return &AESGCMCipher{
		block: block,
		aead:  aead,
		limit: MaxGCMEncryptionsPerKey,
	}, nil
}

// Encrypt encrypts plaintext bytes with GCM mode using a freshly generated random nonce.
// Returns [Nonce][Ciphertext + Tag].
func (a *AESGCMCipher) Encrypt(plaintext []byte) ([]byte, error) {
	return a.EncryptWithAAD(plaintext, nil)
}

// EncryptWithAAD encrypts plaintext bytes with additional authenticated data (AAD).
// It returns ErrNonceExhausted once the key has performed MaxGCMEncryptionsPerKey
// encryptions; retire the key (and cipher) and continue with a fresh one.
func (a *AESGCMCipher) EncryptWithAAD(plaintext, aad []byte) ([]byte, error) {
	if a == nil || a.aead == nil {
		return nil, sentinelf(ErrInvalidParameter, "AES-GCM cipher is not initialized")
	}
	// Generate the nonce before charging the budget: a failure of the random source
	// must not consume an encryption from the per-key budget.
	nonce := make([]byte, a.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, wrapIf(err, "failed to generate random nonce")
	}
	limit := a.limit
	if limit == 0 {
		limit = MaxGCMEncryptionsPerKey
	}
	if a.uses.Add(1) > limit {
		return nil, sentinelf(ErrNonceExhausted, "AES-GCM key has performed %d encryptions (limit %d): rotate the key", a.uses.Load(), limit)
	}
	return a.aead.Seal(nonce, nonce, plaintext, aad), nil
}

// Decrypt decrypts and authenticates ciphertext bytes.
func (a *AESGCMCipher) Decrypt(ciphertext []byte) ([]byte, error) {
	return a.DecryptWithAAD(ciphertext, nil)
}

// DecryptWithAAD decrypts and authenticates ciphertext bytes with additional authenticated data (AAD).
// A truncated ciphertext, a corrupted tag, the wrong key, or the wrong AAD all fail with
// ErrInvalidCiphertext, so callers can classify authentication failures with errors.Is.
func (a *AESGCMCipher) DecryptWithAAD(ciphertext, aad []byte) ([]byte, error) {
	if a == nil || a.aead == nil {
		return nil, sentinelf(ErrInvalidParameter, "AES-GCM cipher is not initialized")
	}
	nonceSize := a.aead.NonceSize()
	minLen := nonceSize + a.aead.Overhead()
	if len(ciphertext) < minLen {
		return nil, sentinelf(ErrInvalidCiphertext, "ciphertext too short for AES-GCM: got %d bytes, minimum is %d", len(ciphertext), minLen)
	}

	nonce := ciphertext[:nonceSize]
	encryptedData := ciphertext[nonceSize:]

	plainBytes, err := a.aead.Open(nil, nonce, encryptedData, aad)
	if err != nil {
		return nil, wrapSentinel(err, ErrInvalidCiphertext, "failed to decrypt or authenticate GCM")
	}

	return plainBytes, nil
}

// EncryptString encrypts a plaintext string and returns a base64-encoded ciphertext.
func (a *AESGCMCipher) EncryptString(plaintext string) (string, error) {
	cipherBytes, err := a.Encrypt([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipherBytes), nil
}

// DecryptString decodes a base64-encoded ciphertext and returns the decrypted plaintext string.
// Invalid base64 and authentication failures are both reported as ErrInvalidCiphertext.
func (a *AESGCMCipher) DecryptString(ciphertext string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", wrapSentinel(err, ErrInvalidCiphertext, "failed to decode base64 for AES-GCM decryption")
	}
	plainBytes, err := a.Decrypt(cipherBytes)
	if err != nil {
		return "", err
	}
	return string(plainBytes), nil
}

// XChaCha20Poly1305Cipher implements authenticated symmetric encryption (AEAD) using
// XChaCha20-Poly1305 with an extended 192-bit (24-byte) nonce (RFC 8439 / draft-irtf-cfrg-xchacha-01).
//
// Ciphertext wire format: [Nonce (24 bytes)][Ciphertext][Poly1305 Tag (16 bytes)].
//
// Cryptographic Advantages & Security Properties:
//  1. Extended Nonce (192-bit):
//     Standard AES-GCM and ChaCha20 employ 96-bit (12-byte) nonces. Under random generation,
//     birthday-bound collisions become non-negligible around 2^32 invocations, demanding strict
//     message caps or stateful counters (NIST SP 800-38D).
//     In contrast, XChaCha20-Poly1305's 192-bit nonce allows stateless, random nonce generation
//     with negligible collision probability: the first collision becomes likely around 2^96
//     invocations (birthday bound q^2 / 2^193), so at 2^64 encryptions under one key the risk is
//     about 2^-65, not 2^-96.
//  2. Constant-Time by Construction:
//     ChaCha20 uses simple Add-Rotate-XOR (ARX) operations that execute in constant time across
//     all CPU architectures, making it inherently immune to software AES cache-timing side-channel attacks.
type XChaCha20Poly1305Cipher struct {
	aead cipher.AEAD
}

var (
	_ Cipher     = (*XChaCha20Poly1305Cipher)(nil)
	_ AEADCipher = (*XChaCha20Poly1305Cipher)(nil)
)

// NewXChaCha20Poly1305Cipher creates an XChaCha20-Poly1305 cipher instance.
// Key size must be exactly 32 bytes (256 bits).
func NewXChaCha20Poly1305Cipher(key []byte) (*XChaCha20Poly1305Cipher, error) {
	if err := ValidateKeySize(key, "xchacha20-poly1305"); err != nil {
		return nil, err
	}

	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, wrapIf(err, "failed to create XChaCha20-Poly1305 cipher")
	}

	return &XChaCha20Poly1305Cipher{
		aead: aead,
	}, nil
}

// UnsafeAEAD returns the underlying XChaCha20-Poly1305 cipher.AEAD, for interop and tests only.
//
// XChaCha20-Poly1305 has no per-key usage counter, and this handle bypasses the nonce
// generation in EncryptWithAAD: a caller that seals through it must generate a fresh random
// 24-byte nonce per message itself, or confidentiality and integrity both break. Prefer
// EncryptWithAAD / DecryptWithAAD.
func (c *XChaCha20Poly1305Cipher) UnsafeAEAD() cipher.AEAD {
	return c.aead
}

// Encrypt encrypts plaintext bytes using a freshly generated random 24-byte nonce.
// Returns [24-byte Nonce][Ciphertext + 16-byte Poly1305 Tag].
func (c *XChaCha20Poly1305Cipher) Encrypt(plaintext []byte) ([]byte, error) {
	return c.EncryptWithAAD(plaintext, nil)
}

// EncryptWithAAD encrypts plaintext bytes with additional authenticated data (AAD).
// Returns [24-byte Nonce][Ciphertext + 16-byte Poly1305 Tag].
func (c *XChaCha20Poly1305Cipher) EncryptWithAAD(plaintext, aad []byte) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, sentinelf(ErrInvalidParameter, "XChaCha20-Poly1305 cipher is not initialized")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, wrapIf(err, "failed to generate random nonce")
	}
	return c.aead.Seal(nonce, nonce, plaintext, aad), nil
}

// Decrypt decrypts and authenticates ciphertext bytes.
func (c *XChaCha20Poly1305Cipher) Decrypt(ciphertext []byte) ([]byte, error) {
	return c.DecryptWithAAD(ciphertext, nil)
}

// DecryptWithAAD decrypts and authenticates ciphertext bytes with additional authenticated data (AAD).
// A truncated ciphertext, a corrupted tag, the wrong key, or the wrong AAD all fail with
// ErrInvalidCiphertext, so callers can classify authentication failures with errors.Is.
func (c *XChaCha20Poly1305Cipher) DecryptWithAAD(ciphertext, aad []byte) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, sentinelf(ErrInvalidParameter, "XChaCha20-Poly1305 cipher is not initialized")
	}
	nonceSize := c.aead.NonceSize()
	minLen := nonceSize + c.aead.Overhead()
	if len(ciphertext) < minLen {
		return nil, sentinelf(ErrInvalidCiphertext, "ciphertext too short for XChaCha20-Poly1305: got %d bytes, minimum is %d", len(ciphertext), minLen)
	}

	nonce := ciphertext[:nonceSize]
	encryptedData := ciphertext[nonceSize:]

	plainBytes, err := c.aead.Open(nil, nonce, encryptedData, aad)
	if err != nil {
		return nil, wrapSentinel(err, ErrInvalidCiphertext, "failed to decrypt or authenticate XChaCha20-Poly1305")
	}

	return plainBytes, nil
}

// EncryptString encrypts a plaintext string and returns a base64-encoded ciphertext.
func (c *XChaCha20Poly1305Cipher) EncryptString(plaintext string) (string, error) {
	cipherBytes, err := c.Encrypt([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipherBytes), nil
}

// DecryptString decodes a base64-encoded ciphertext and returns the decrypted plaintext string.
// Invalid base64 and authentication failures are both reported as ErrInvalidCiphertext.
func (c *XChaCha20Poly1305Cipher) DecryptString(ciphertext string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", wrapSentinel(err, ErrInvalidCiphertext, "failed to decode base64 for XChaCha20-Poly1305 decryption")
	}
	plainBytes, err := c.Decrypt(cipherBytes)
	if err != nil {
		return "", err
	}
	return string(plainBytes), nil
}
