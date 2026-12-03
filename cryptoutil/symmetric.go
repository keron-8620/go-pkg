package cryptoutil

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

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
//
// Recommendations for High-Throughput & Production Deployments:
//  1. Key Rotation: Automate periodic key rotation (e.g. every 90 days or after message volume limits).
//  2. Ephemeral Subkeys: Use HKDF-SHA256 to derive distinct subkeys per session, tenant, or data partition.
//  3. Structured Nonces: If single-key throughput must exceed 2^32 messages, use deterministic counter-based
//     nonces (e.g. 32-bit instance ID + 64-bit monotonic counter) or extended-nonce algorithms (e.g. XChaCha20-Poly1305).
type AESGCMCipher struct {
	block cipher.Block
	aead  cipher.AEAD
}

var (
	_ Cipher     = (*AESGCMCipher)(nil)
	_ AEADCipher = (*AESGCMCipher)(nil)
)

// Block returns the underlying AES block cipher.
func (a *AESGCMCipher) Block() cipher.Block {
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
	}, nil
}

// Encrypt encrypts plaintext bytes with GCM mode using a freshly generated random nonce.
// Returns [Nonce][Ciphertext + Tag].
func (a *AESGCMCipher) Encrypt(plaintext []byte) ([]byte, error) {
	return a.EncryptWithAAD(plaintext, nil)
}

// EncryptWithAAD encrypts plaintext bytes with additional authenticated data (AAD).
func (a *AESGCMCipher) EncryptWithAAD(plaintext, aad []byte) ([]byte, error) {
	nonce := make([]byte, a.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, wrapIf(err, "failed to generate random nonce")
	}
	return a.aead.Seal(nonce, nonce, plaintext, aad), nil
}

// Decrypt decrypts and authenticates ciphertext bytes.
func (a *AESGCMCipher) Decrypt(ciphertext []byte) ([]byte, error) {
	return a.DecryptWithAAD(ciphertext, nil)
}

// DecryptWithAAD decrypts and authenticates ciphertext bytes with additional authenticated data (AAD).
func (a *AESGCMCipher) DecryptWithAAD(ciphertext, aad []byte) ([]byte, error) {
	nonceSize := a.aead.NonceSize()
	minLen := nonceSize + a.aead.Overhead()
	if len(ciphertext) < minLen {
		return nil, sentinelf(ErrInvalidCiphertext, "ciphertext too short for AES-GCM: got %d bytes, minimum is %d", len(ciphertext), minLen)
	}

	nonce := ciphertext[:nonceSize]
	encryptedData := ciphertext[nonceSize:]

	plainBytes, err := a.aead.Open(nil, nonce, encryptedData, aad)
	if err != nil {
		return nil, wrapIf(err, "failed to decrypt or authenticate GCM")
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
func (a *AESGCMCipher) DecryptString(ciphertext string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", wrapIf(err, "failed to decode base64 for AES-GCM decryption")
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

// AEAD returns the underlying cipher.AEAD instance.
func (c *XChaCha20Poly1305Cipher) AEAD() cipher.AEAD {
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
func (c *XChaCha20Poly1305Cipher) DecryptWithAAD(ciphertext, aad []byte) ([]byte, error) {
	nonceSize := c.aead.NonceSize()
	minLen := nonceSize + c.aead.Overhead()
	if len(ciphertext) < minLen {
		return nil, sentinelf(ErrInvalidCiphertext, "ciphertext too short for XChaCha20-Poly1305: got %d bytes, minimum is %d", len(ciphertext), minLen)
	}

	nonce := ciphertext[:nonceSize]
	encryptedData := ciphertext[nonceSize:]

	plainBytes, err := c.aead.Open(nil, nonce, encryptedData, aad)
	if err != nil {
		return nil, wrapIf(err, "failed to decrypt or authenticate XChaCha20-Poly1305")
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
func (c *XChaCha20Poly1305Cipher) DecryptString(ciphertext string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", wrapIf(err, "failed to decode base64 for XChaCha20-Poly1305 decryption")
	}
	plainBytes, err := c.Decrypt(cipherBytes)
	if err != nil {
		return "", err
	}
	return string(plainBytes), nil
}
