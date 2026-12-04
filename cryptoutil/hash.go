package cryptoutil

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"strings"
	"sync"
)

// SHA256Hasher implements Hasher for SHA-256.
type SHA256Hasher struct{}

// NewSHA256Hasher creates a SHA256Hasher instance.
func NewSHA256Hasher() *SHA256Hasher {
	return &SHA256Hasher{}
}

// DigestSize returns the length in bytes of a SHA-256 digest.
func (h *SHA256Hasher) DigestSize() int { return sha256.Size }

// Hash computes the SHA-256 digest of input data.
func (h *SHA256Hasher) Hash(data []byte) ([]byte, error) {
	digest := sha256.Sum256(data)
	return digest[:], nil
}

// Verify checks whether data matches the expected SHA-256 digest bytes in constant time.
func (h *SHA256Hasher) Verify(data, expectedHash []byte) (bool, error) {
	actualHash, err := h.Hash(data)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(actualHash, expectedHash) == 1, nil
}

// HashHex computes the SHA-256 digest and returns a lower-case hexadecimal string.
func (h *SHA256Hasher) HashHex(data string) (string, error) {
	digest, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest), nil
}

// HashBase64 computes the SHA-256 digest and returns a standard base64 string.
func (h *SHA256Hasher) HashBase64(data string) (string, error) {
	digest, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(digest), nil
}

// VerifyHex checks whether data matches a hex-encoded SHA-256 string (case-insensitive).
func (h *SHA256Hasher) VerifyHex(data, expectedHex string) (bool, error) {
	expectedBytes, err := hex.DecodeString(strings.TrimSpace(expectedHex))
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid hex format in expected hash")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// VerifyBase64 checks whether data matches a base64-encoded SHA-256 string.
// Standard and URL-safe alphabets, padded or raw, are accepted.
func (h *SHA256Hasher) VerifyBase64(data, expectedBase64 string) (bool, error) {
	expectedBytes, err := decodeBase64Any(expectedBase64)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid base64 format in expected hash")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// SHA512Hasher implements Hasher for SHA-512.
type SHA512Hasher struct{}

// NewSHA512Hasher creates a SHA512Hasher instance.
func NewSHA512Hasher() *SHA512Hasher {
	return &SHA512Hasher{}
}

// DigestSize returns the length in bytes of a SHA-512 digest.
func (h *SHA512Hasher) DigestSize() int { return sha512.Size }

// Hash computes the SHA-512 digest of input data.
func (h *SHA512Hasher) Hash(data []byte) ([]byte, error) {
	digest := sha512.Sum512(data)
	return digest[:], nil
}

// Verify checks whether data matches the expected SHA-512 digest bytes in constant time.
func (h *SHA512Hasher) Verify(data, expectedHash []byte) (bool, error) {
	actualHash, err := h.Hash(data)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(actualHash, expectedHash) == 1, nil
}

// HashHex computes the SHA-512 digest and returns a lower-case hexadecimal string.
func (h *SHA512Hasher) HashHex(data string) (string, error) {
	digest, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest), nil
}

// HashBase64 computes the SHA-512 digest and returns a standard base64 string.
func (h *SHA512Hasher) HashBase64(data string) (string, error) {
	digest, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(digest), nil
}

// VerifyHex checks whether data matches a hex-encoded SHA-512 string (case-insensitive).
func (h *SHA512Hasher) VerifyHex(data, expectedHex string) (bool, error) {
	expectedBytes, err := hex.DecodeString(strings.TrimSpace(expectedHex))
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid hex format in expected hash")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// VerifyBase64 checks whether data matches a base64-encoded SHA-512 string.
// Standard and URL-safe alphabets, padded or raw, are accepted.
func (h *SHA512Hasher) VerifyBase64(data, expectedBase64 string) (bool, error) {
	expectedBytes, err := decodeBase64Any(expectedBase64)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid base64 format in expected hash")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// HMACType represents the HMAC algorithm type.
type HMACType string

const (
	// HMACSHA256 represents the HMAC-SHA256 algorithm.
	HMACSHA256 HMACType = "hmac-sha256"
	// HMACSHA512 represents the HMAC-SHA512 algorithm.
	HMACSHA512 HMACType = "hmac-sha512"
)

// HMACHasher provides HMAC computing and verification.
//
// Concurrency contract: Hash and its wrappers are safe for concurrent use, and
// Zero may be called concurrently with them. Hash takes a shared (read) lock, so
// concurrent hashes proceed in parallel. Zero wipes the key and makes every
// subsequent Hash/Verify fail with ErrEmptyKey. A Hash that started before Zero
// may still complete with the key it already captured; do not rely on Zero as a
// barrier for in-flight operations (wait for them to finish, then Zero).
type HMACHasher struct {
	mu       sync.RWMutex
	key      []byte
	hmacType HMACType
}

// NewHMACHasher creates an HMAC hasher instance and validates key size and algorithm.
// Defaults to HMAC-SHA256 if hmacType is empty. The key is copied defensively, so callers
// may wipe their key buffer with ZeroBytes immediately after construction.
func NewHMACHasher(key []byte, hmacType HMACType) (*HMACHasher, error) {
	if hmacType == "" {
		hmacType = HMACSHA256
	}

	if hmacType != HMACSHA256 && hmacType != HMACSHA512 {
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported HMAC algorithm: %s", hmacType)
	}

	if err := ValidateKeySize(key, string(hmacType)); err != nil {
		return nil, err
	}

	return &HMACHasher{
		key:      append([]byte(nil), key...),
		hmacType: hmacType,
	}, nil
}

// NewHMACHasherUnchecked creates an HMAC hasher instance without key size validation.
// Use this only when non-standard key sizes are strictly required (e.g. legacy compatibility or test vectors).
// The key is copied defensively. An empty key is still rejected when the hasher is used:
// Hash and Verify return an explicit error instead of authenticating with an empty key.
func NewHMACHasherUnchecked(key []byte, hmacType HMACType) (*HMACHasher, error) {
	if hmacType == "" {
		hmacType = HMACSHA256
	}

	if hmacType != HMACSHA256 && hmacType != HMACSHA512 {
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported HMAC algorithm: %s", hmacType)
	}

	return &HMACHasher{
		key:      append([]byte(nil), key...),
		hmacType: hmacType,
	}, nil
}

// Zero wipes the stored HMAC key. After Zero the hasher is unusable: Hash and
// Verify return an explicit error rather than silently authenticating with an
// empty key.
func (h *HMACHasher) Zero() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ZeroBytes(h.key)
	h.key = nil
}

// DigestSize returns the length in bytes of the HMAC output for the configured algorithm.
// It returns 0 for a nil, zero-value, or unconfigured hasher (whose Hash also fails), so
// callers cannot mistake a default guess for the configured algorithm's output size.
func (h *HMACHasher) DigestSize() int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	switch h.hmacType {
	case HMACSHA256:
		return sha256.Size
	case HMACSHA512:
		return sha512.Size
	default:
		return 0
	}
}

// Hash computes the HMAC digest for input data bytes.
func (h *HMACHasher) Hash(data []byte) ([]byte, error) {
	if h == nil {
		return nil, sentinelf(ErrInvalidParameter, "nil HMACHasher")
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(h.key) == 0 {
		return nil, sentinelf(ErrEmptyKey, "HMAC key is empty (hasher may have been zeroed)")
	}
	var mac hash.Hash
	switch h.hmacType {
	case HMACSHA256:
		mac = hmac.New(sha256.New, h.key)
	case HMACSHA512:
		mac = hmac.New(sha512.New, h.key)
	default:
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported HMAC algorithm: %s", h.hmacType)
	}

	mac.Write(data)
	return mac.Sum(nil), nil
}

// Verify verifies whether data matches expectedMAC using constant-time comparison (crypto/hmac.Equal).
func (h *HMACHasher) Verify(data, expectedMAC []byte) (bool, error) {
	actualMAC, err := h.Hash(data)
	if err != nil {
		return false, err
	}
	return hmac.Equal(actualMAC, expectedMAC), nil
}

// HashHex computes the HMAC digest and returns a lower-case hexadecimal string.
func (h *HMACHasher) HashHex(data string) (string, error) {
	mac, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(mac), nil
}

// HashBase64 computes the HMAC digest and returns a standard base64 string.
func (h *HMACHasher) HashBase64(data string) (string, error) {
	mac, err := h.Hash([]byte(data))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(mac), nil
}

// VerifyHex verifies whether data matches expectedHexMAC (case-insensitive hex).
func (h *HMACHasher) VerifyHex(data, expectedHexMAC string) (bool, error) {
	expectedBytes, err := hex.DecodeString(strings.TrimSpace(expectedHexMAC))
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid hex string in expected HMAC")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// VerifyBase64 verifies whether data matches expectedBase64MAC.
// Standard and URL-safe alphabets, padded or raw, are accepted.
func (h *HMACHasher) VerifyBase64(data, expectedBase64MAC string) (bool, error) {
	expectedBytes, err := decodeBase64Any(expectedBase64MAC)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid base64 string in expected HMAC")
	}
	return h.Verify([]byte(data), expectedBytes)
}

// GenerateHMAC is a convenience function to generate a hex-encoded HMAC.
func GenerateHMAC(data string, key []byte, hmacType HMACType) (string, error) {
	hasher, err := NewHMACHasher(key, hmacType)
	if err != nil {
		return "", err
	}
	return hasher.HashHex(data)
}

// VerifyHMAC is a convenience function to verify a hex-encoded HMAC.
func VerifyHMAC(data, hash string, key []byte, hmacType HMACType) (bool, error) {
	hasher, err := NewHMACHasher(key, hmacType)
	if err != nil {
		return false, err
	}
	return hasher.VerifyHex(data, hash)
}
