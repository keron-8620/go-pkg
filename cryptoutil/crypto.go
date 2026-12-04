// Package cryptoutil provides cryptographic primitives, secure file streaming, and security utilities.
//
// Cryptographic Best Practices & Architecture Guidelines:
//
// 1. Symmetric Encryption:
//   - ALWAYS PREFER AEAD CIPHERS: AES-GCM (NewAESGCMCipher) or XChaCha20-Poly1305 (NewXChaCha20Poly1305Cipher)
//     for data at rest and in transit. Both provide Authenticated Encryption with Associated Data (AEAD),
//     ensuring both confidentiality and tamper-proof integrity.
//   - Nonce Boundary & Key Rotation (NIST SP 800-38D): With 96-bit random nonces, birthday
//     collisions become significant around 2^32 invocations under a single key. Rotate keys
//     periodically (e.g. every 90 days or after volume caps) or derive ephemeral subkeys via HKDF.
//     AESGCMCipher enforces this budget per instance: EncryptWithAAD returns ErrNonceExhausted
//     after MaxGCMEncryptionsPerKey encryptions instead of silently exceeding it. Use one
//     cipher per key and do not copy it after first use; copies would each get a fresh budget.
//   - High-Throughput & Stateless Environments: Use XChaCha20-Poly1305 (NewXChaCha20Poly1305Cipher).
//     Its extended 192-bit nonce permits safe random nonce generation without birthday collisions,
//     and its ARX construction guarantees constant-time execution on all CPU architectures without AES-NI.
//   - Unauthenticated CBC mode is intentionally not provided: use an AEAD
//     cipher (AES-GCM or XChaCha20-Poly1305) for every new use case.
//
// 2. Stream and File Encryption:
//   - ALWAYS use AESFileEncryptor (NewAESFileEncryptor) for files, blobs, and streams.
//     It chunks data in 64 KiB blocks using the Rogaway STREAM construction (chunk-index
//     and termination flag embedded into AAD), preventing chunk reordering, block insertion,
//     within-stream chunk replay, and truncation attacks. Whole-file substitution or rollback
//     under one master key is only detectable when the caller binds context with
//     EncryptStreamWithAAD/EncryptFileWithAAD; the format alone cannot tell two valid files apart.
//   - The on-disk format is a single v1: a 50-byte authenticated header carrying a
//     16-byte key ID (DeriveKeyID, overridable with SetKeyID) plus HKDF salt and base
//     nonce; see FORMAT.md for the byte layout and known-answer vectors.
//   - Atomic temp-file swapping and strict 0600 file permissions are enforced by EncryptFile/DecryptFile
//     on POSIX systems. On Windows os.Chmod cannot express 0600: the temp file only clears the
//     read-only bit and inherits the destination directory's ACL, so protect that directory.
//   - DecryptStream writes plaintext incrementally chunk-by-chunk. If the stream fails authentication
//     midway, dst retains partial plaintext. For files, always prefer DecryptFile for atomic rollback.
//
// 3. Password Hashing and Key Derivation:
//   - For Human Passwords: ALWAYS PREFER Argon2idHasher (NewArgon2idHasher) (RFC 9106 / PHC winner)
//     or ScryptHasher / BcryptHasher for storing authentication credentials. All three algorithms are
//     intentionally memory/CPU hard to thwart offline GPU/ASIC brute-force cracking.
//   - NEVER store passwords using plain digests like SHA-256 or SHA-512.
//   - For Master Secret & Session Subkey Derivation: Use HKDF (RFC 5869, HKDFSHA256, DeriveSubkeyHKDF)
//     to derive independent, cryptographically isolated subkeys for sessions, tenants, or data partitions.
//   - Use KeyManager (DeriveKeyFromBytes) for deriving cryptographic master keys from passphrases with proper salting.
//
// 4. Message Authentication and Integrity:
//   - Use HMACHasher (NewHMACHasher) with HMAC-SHA256 or HMAC-SHA512 for verifying data integrity
//     and message authenticity. Plain SHA digests without secret keys do not provide authenticity
//     and are vulnerable to length-extension attacks.
//
// 5. Memory Sanitization & Constant-Time Defense:
//   - Go strings are immutable and cannot be zeroed in memory. For maximum security, handle passwords,
//     keys, and decrypted plaintexts as []byte and wipe them immediately using ZeroBytes().
//   - ZeroBytes() applies a compiler memory barrier (runtime.KeepAlive) to prevent dead-store elimination.
//     Wiping is best-effort: it clears the slice it is given, but not copies already made by string
//     conversions, the runtime, or expanded cipher key schedules. Password verification paths in this
//     package keep the credential as []byte through the KDF instead of converting it to string.
//   - All hash and MAC verifications in this package employ constant-time comparisons (crypto/subtle)
//     to eliminate side-channel timing leaks.
package cryptoutil

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// Cipher defines the core symmetric encryption and decryption interface for byte slices.
type Cipher interface {
	// Encrypt encrypts plaintext bytes and returns the ciphertext bytes (including IV/nonce where applicable).
	Encrypt(plaintext []byte) ([]byte, error)

	// Decrypt decrypts ciphertext bytes and returns the original plaintext bytes.
	Decrypt(ciphertext []byte) ([]byte, error)
}

// AEADCipher defines the authenticated symmetric cipher interface supporting Additional Authenticated Data (AAD).
type AEADCipher interface {
	Cipher

	// EncryptWithAAD encrypts plaintext bytes with additional authenticated data.
	EncryptWithAAD(plaintext, aad []byte) ([]byte, error)

	// DecryptWithAAD decrypts and authenticates ciphertext bytes with additional authenticated data.
	DecryptWithAAD(ciphertext, aad []byte) ([]byte, error)
}

// Hasher defines the contract for computing and verifying cryptographic hashes.
type Hasher interface {
	// Hash computes the hash of the input byte slice.
	Hash(data []byte) ([]byte, error)

	// Verify checks whether data matches the expected hash.
	Verify(data, hash []byte) (bool, error)
}

// FormattedHasher is an optional interface for hashers whose Hash output is already a
// self-describing ASCII string (for example PHC or bcrypt) instead of a raw digest.
//
// HashStringAuto consults this interface instead of inspecting the first byte of the
// output, so raw digests that happen to begin with '$' are never misclassified.
type FormattedHasher interface {
	Hasher

	// HashIsFormatted reports whether Hash returns a formatted string that should be
	// returned verbatim by HashStringAuto.
	HashIsFormatted() bool
}

// EncryptString encrypts a plaintext string with the cipher and returns a base64-encoded ciphertext.
func EncryptString(c Cipher, plaintext string) (string, error) {
	if c == nil {
		return "", sentinelf(ErrInvalidParameter, "cipher cannot be nil")
	}
	cipherBytes, err := c.Encrypt([]byte(plaintext))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipherBytes), nil
}

// DecryptString decodes a base64-encoded ciphertext string and decrypts it with the cipher.
// Invalid base64 and authentication failures are both reported as ErrInvalidCiphertext.
func DecryptString(c Cipher, ciphertext string) (string, error) {
	if c == nil {
		return "", sentinelf(ErrInvalidParameter, "cipher cannot be nil")
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", wrapSentinel(err, ErrInvalidCiphertext, "failed to decode base64 ciphertext")
	}
	plainBytes, err := c.Decrypt(cipherBytes)
	if err != nil {
		return "", err
	}
	return string(plainBytes), nil
}

// HashStringAuto computes the hash of a string using hasher and returns it in the
// hasher's natural string form.
//
// Hashers implementing FormattedHasher with HashIsFormatted() == true (bcrypt, scrypt,
// and Argon2id) return their self-describing PHC/bcrypt string directly. All other
// hashers (SHA-256, SHA-512, HMAC, and custom implementations) return standard base64.
//
// For raw-digest hashers, use HashHex or HashBase64 when the encoding is known in
// advance: those are unambiguous and cheaper to verify. HashStringAuto is the only
// package-level helper that adapts its encoding to the hasher type.
//
// This never infers the format from the first byte of the digest, so a raw SHA-256 or
// HMAC digest that happens to begin with '$' (0x24) is still encoded as base64.
func HashStringAuto(h Hasher, data string) (string, error) {
	if h == nil {
		return "", sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	hashBytes, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	if fh, ok := h.(FormattedHasher); ok && fh.HashIsFormatted() {
		return string(hashBytes), nil
	}
	return base64.StdEncoding.EncodeToString(hashBytes), nil
}

// HashHex computes the hash of a string and returns a lowercase hexadecimal encoded string.
func HashHex(h Hasher, data string) (string, error) {
	if h == nil {
		return "", sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	hashBytes, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hashBytes), nil
}

// HashBase64 computes the hash of a string and returns a standard base64 encoded string.
func HashBase64(h Hasher, data string) (string, error) {
	if h == nil {
		return "", sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	hashBytes, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(hashBytes), nil
}

// isPureHex checks whether s contains only valid hexadecimal characters with even length.
func isPureHex(s string) bool {
	if len(s) == 0 || len(s)%2 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

// decodeIfPureHex decodes s when it is a non-empty, even-length hexadecimal string.
func decodeIfPureHex(s string) ([]byte, bool) {
	if !isPureHex(s) {
		return nil, false
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil, false
	}
	return b, true
}

// VerifyStringAuto checks whether data matches the expected hash using best-effort
// encoding detection. It flexibly accepts PHC/Bcrypt formatted strings ($...$),
// hexadecimal digests, or Base64 strings (standard or URL-safe, padded or raw).
//
// Candidate encodings are decoded first and then compared against the hasher output
// length. That disambiguates strings which are valid in more than one alphabet, such
// as a Base64 digest consisting only of hexadecimal characters, without guessing.
//
// Best Practice & Strict Verification Notice:
// VerifyStringAuto is designed as a convenience helper for heterogeneous or user-supplied
// configuration inputs where the digest encoding is not known in advance. In strict,
// high-assurance production pipelines where the encoding format is predetermined by
// protocol, callers should ALWAYS PREFER calling VerifyHex or VerifyBase64 directly. This
// eliminates decoding ambiguity, prevents false-positive fallbacks, and reduces CPU overhead.
//
// Detection of formatted passwords is safe because neither hex nor base64 output can
// begin with '$'.
//
// A hasher that reports HashIsFormatted (such as the PHC password hashers) only
// accepts the formatted form: raw hexadecimal or Base64 input is rejected with
// ErrInvalidHashFormat before any digest is derived, so an accidental call cannot
// trigger an expensive KDF just to discover the input can never match.
func VerifyStringAuto(h Hasher, data, hash string) (bool, error) {
	if h == nil {
		return false, sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	trimmed := strings.TrimSpace(hash)
	if len(trimmed) == 0 {
		return false, sentinelf(ErrInvalidHashFormat, "hash cannot be empty")
	}

	// 1. Direct formatted string (e.g. $scrypt$... or $2a$...)
	if strings.HasPrefix(trimmed, "$") {
		return h.Verify([]byte(data), []byte(trimmed))
	}

	// 2. A hasher that only produces self-describing hash strings (such as the PHC
	// password hashers) cannot verify a raw digest. Reject those inputs here so
	// the length-probe fallback below never derives an expensive digest (for
	// example a full bcrypt/Argon2id computation) just to discover a mismatch.
	if fh, ok := h.(FormattedHasher); ok && fh.HashIsFormatted() {
		return false, sentinelf(ErrInvalidHashFormat, "hash must be a formatted hash string for this hasher")
	}

	// 3. Decode both candidate encodings. Only the candidate whose decoded length
	// equals the hasher output length is verified; this avoids misclassifying a
	// Base64 digest that happens to contain only hexadecimal characters.
	hexBytes, hexOK := decodeIfPureHex(trimmed)
	b64Bytes, b64Err := decodeBase64Any(trimmed)
	b64OK := b64Err == nil && len(b64Bytes) > 0
	if !hexOK && !b64OK {
		return false, sentinelf(ErrInvalidHashFormat, "hash is neither valid hexadecimal nor valid base64")
	}

	// 4. Prefer the hasher's declared digest size: it avoids computing a digest
	// that is thrown away, which matters for expensive custom hashers.
	if digestLen, ok := hasherDigestSize(h); ok {
		if hexOK && len(hexBytes) == digestLen {
			return h.Verify([]byte(data), hexBytes)
		}
		if b64OK && len(b64Bytes) == digestLen {
			return h.Verify([]byte(data), b64Bytes)
		}
		return false, nil
	}

	// 5. Fallback for hashers that cannot report their output size: compute one
	// digest to learn the length. Built-in SHA-2/HMAC hashers implement
	// DigestSizer, so this path only applies to custom implementations.
	digest, err := h.Hash([]byte(data))
	if err != nil {
		return false, err
	}
	digestLen := len(digest)

	if hexOK && len(hexBytes) == digestLen {
		return h.Verify([]byte(data), hexBytes)
	}
	if b64OK && len(b64Bytes) == digestLen {
		return h.Verify([]byte(data), b64Bytes)
	}

	// Decoded successfully, but neither candidate matches the hasher output
	// length: report a clean mismatch instead of guessing.
	return false, nil
}

// digestSizer is implemented by hashers that can report their output length in
// bytes without computing a digest. VerifyStringAuto uses it to avoid hashing
// the input twice (once for the length probe, once for verification).
type digestSizer interface {
	DigestSize() int
}

// hasherDigestSize reports the hasher's digest size when it declares a positive one.
func hasherDigestSize(h Hasher) (int, bool) {
	ds, ok := h.(digestSizer)
	if !ok {
		return 0, false
	}
	n := ds.DigestSize()
	return n, n > 0
}

// VerifyHex checks whether data matches a hex-encoded expected hash using hasher.
func VerifyHex(h Hasher, data, expectedHex string) (bool, error) {
	if h == nil {
		return false, sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	hashBytes, err := hex.DecodeString(strings.TrimSpace(expectedHex))
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode hex hash")
	}
	return h.Verify([]byte(data), hashBytes)
}

// VerifyBase64 checks whether data matches a base64-encoded expected hash using hasher.
// Standard and URL-safe alphabets, with or without padding, are accepted.
func VerifyBase64(h Hasher, data, expectedBase64 string) (bool, error) {
	if h == nil {
		return false, sentinelf(ErrInvalidParameter, "hasher cannot be nil")
	}
	hashBytes, err := decodeBase64Any(expectedBase64)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode base64 hash")
	}
	return h.Verify([]byte(data), hashBytes)
}
