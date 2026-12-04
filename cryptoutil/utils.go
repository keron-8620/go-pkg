package cryptoutil

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"io"
	"math/big"
	"runtime"
	"strings"
	"unicode/utf8"
)

// MaxRandomBytes caps the size of a single GenerateRandomBytes (and therefore
// GenerateRandomBase64/GenerateRandomHex/GenerateRandomAlphanumeric) request.
// Random material is usually a key, token, or salt; multi-megabyte requests are
// almost always a caller bug or an attempt to exhaust memory, so they are rejected
// with ErrInvalidParameter instead of allocating.
const MaxRandomBytes = 16 << 20 // 16 MiB

// GenerateRandomBytes generates cryptographically secure random bytes of the specified length.
// Negative lengths and lengths above MaxRandomBytes are rejected.
func GenerateRandomBytes(length int) ([]byte, error) {
	if length < 0 {
		return nil, sentinelf(ErrInvalidParameter, "length cannot be negative: %d", length)
	}
	if length > MaxRandomBytes {
		return nil, sentinelf(ErrInvalidParameter, "length %d exceeds maximum random request of %d bytes", length, MaxRandomBytes)
	}
	b := make([]byte, length)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, wrapIf(err, "failed to generate random bytes")
	}
	return b, nil
}

// GenerateRandomBase64 generates a URL-safe base64 string derived from byteLength random bytes.
// The result is unpadded (RawURLEncoding) and contains no '=' characters, which makes it suitable
// for tokens, identifiers, and URL path segments. Its length is ceil(4*byteLength/3) characters
// (for example byteLength=16 yields a 22-character token); byteLength is the entropy input, not
// the output length. Use GenerateRandomAlphanumeric for an exact output length.
func GenerateRandomBase64(byteLength int) (string, error) {
	b, err := GenerateRandomBytes(byteLength)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// GenerateRandomHex generates a hexadecimal random string derived from length random bytes (result length is 2*length).
func GenerateRandomHex(length int) (string, error) {
	b, err := GenerateRandomBytes(length)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

const alphanumericCharset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// GenerateRandomAlphanumeric generates an alphanumeric string of exactly length characters.
// It uses batch CSPRNG reading with unbiased rejection sampling (threshold 248 = 62 * 4)
// to eliminate modulo bias and achieve zero per-character heap allocation.
// length is expressed in bytes/characters (the output is ASCII) and must not exceed MaxRandomBytes.
func GenerateRandomAlphanumeric(length int) (string, error) {
	if length < 0 {
		return "", sentinelf(ErrInvalidParameter, "length cannot be negative: %d", length)
	}
	if length > MaxRandomBytes {
		return "", sentinelf(ErrInvalidParameter, "length %d exceeds maximum random request of %d bytes", length, MaxRandomBytes)
	}
	if length == 0 {
		return "", nil
	}

	result := make([]byte, length)
	// 62 * 4 = 248. Bytes >= 248 are discarded (rejection rate 8/256 = 3.125%).
	const (
		charsetLen = byte(len(alphanumericCharset))
		maxValid   = byte(248)
	)

	// Buffer size: allocate enough random bytes so that a single ReadFull suffices in >99.9% of cases.
	bufSize := length + length/16 + 8
	buf := make([]byte, bufSize)

	written := 0
	for written < length {
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return "", wrapIf(err, "failed to generate random bytes")
		}
		for _, b := range buf {
			if b < maxValid {
				result[written] = alphanumericCharset[b%charsetLen]
				written++
				if written == length {
					break
				}
			}
		}
	}

	return string(result), nil
}

// GenerateRandomInt generates a cryptographically secure random integer in the range [min, max].
func GenerateRandomInt(min, max int64) (int64, error) {
	if min > max {
		return 0, sentinelf(ErrInvalidParameter, "min (%d) cannot be greater than max (%d)", min, max)
	}
	if min == max {
		return min, nil
	}

	// Calculate range = max - min + 1 using big.Int to prevent int64 overflow
	minBig := new(big.Int).SetInt64(min)
	maxBig := new(big.Int).SetInt64(max)
	rangeBig := new(big.Int).Sub(maxBig, minBig)
	rangeBig.Add(rangeBig, big.NewInt(1))

	n, err := rand.Int(rand.Reader, rangeBig)
	if err != nil {
		return 0, wrapIf(err, "failed to generate random integer")
	}

	resBig := new(big.Int).Add(n, minBig)
	return resBig.Int64(), nil
}

// EncodeBase64 encodes byte data to a standard base64 string.
func EncodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// decodeBase64Any decodes standard or URL-safe base64, with or without padding.
// Surrounding whitespace is ignored. It is the shared decoder behind DecodeBase64,
// IsValidBase64, and the encoding-tolerant verification helpers.
func decodeBase64Any(data string) ([]byte, error) {
	trimmed := strings.TrimSpace(data)
	if trimmed == "" {
		return nil, sentinelf(ErrInvalidParameter, "base64 input cannot be empty")
	}
	encodings := [...]*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var lastErr error
	for _, enc := range encodings {
		decoded, err := enc.DecodeString(trimmed)
		if err == nil {
			return decoded, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// DecodeBase64 decodes a base64 string to byte data. Standard and URL-safe alphabets,
// with or without padding, are accepted, and surrounding whitespace is ignored.
func DecodeBase64(data string) ([]byte, error) {
	res, err := decodeBase64Any(data)
	if err != nil {
		return nil, wrapIf(err, "failed to decode base64")
	}
	return res, nil
}

// EncodeHex encodes byte data to a hexadecimal string.
func EncodeHex(data []byte) string {
	return hex.EncodeToString(data)
}

// DecodeHex decodes a hexadecimal string to byte data. Surrounding whitespace is ignored.
func DecodeHex(data string) ([]byte, error) {
	res, err := hex.DecodeString(strings.TrimSpace(data))
	if err != nil {
		return nil, wrapIf(err, "failed to decode hex")
	}
	return res, nil
}

// IsValidBase64 checks whether the string is valid base64 (standard or URL-safe,
// padded or raw). Surrounding whitespace is ignored. The empty string is not
// considered valid key material.
func IsValidBase64(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	_, err := decodeBase64Any(trimmed)
	return err == nil
}

// IsValidHex checks whether the string is valid hexadecimal encoded. Surrounding
// whitespace is ignored, matching DecodeHex. The empty string is not considered
// valid key material.
func IsValidHex(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	_, err := hex.DecodeString(trimmed)
	return err == nil
}

// PadRight pads the string on the right with pad until it contains at least length
// Unicode characters (runes), matching TruncateString's rune-based semantics. The
// string is never shortened. pad is appended as a single byte, so use an ASCII pad.
func PadRight(s string, pad byte, length int) string {
	n := utf8.RuneCountInString(s)
	if n >= length {
		return s
	}
	padding := make([]byte, length-n)
	for i := range padding {
		padding[i] = pad
	}
	return s + string(padding)
}

// PadLeft pads the string on the left with pad until it contains at least length
// Unicode characters (runes), matching TruncateString's rune-based semantics. The
// string is never shortened. pad is prepended as a single byte, so use an ASCII pad.
func PadLeft(s string, pad byte, length int) string {
	n := utf8.RuneCountInString(s)
	if n >= length {
		return s
	}
	padding := make([]byte, length-n)
	for i := range padding {
		padding[i] = pad
	}
	return string(padding) + s
}

// TruncateString safely truncates a string to at most maxRunes Unicode characters without breaking UTF-8 runes.
func TruncateString(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// SafeEqual compares two strings using crypto/subtle. The comparison itself is
// constant time, which matters when one side is a secret (a MAC, a token): content
// differences are not observable through timing. Length is not hidden, though:
// subtle.ConstantTimeCompare returns false immediately when the lengths differ, so
// only the (non-secret) length of either input can be inferred.
func SafeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// SafeEqualBytes is SafeEqual for byte slices: constant time for equal-length inputs,
// immediate false (and therefore a length observation) when the lengths differ.
func SafeEqualBytes(a, b []byte) bool {
	return subtle.ConstantTimeCompare(a, b) == 1
}

// ZeroBytes securely wipes a byte slice by overwriting all elements with zero.
// runtime.KeepAlive keeps the backing array reachable so the compiler cannot treat the
// zeroing loop as dead stores: it is a liveness hint for the optimizer, not a hardware
// memory barrier. Wiping is still best-effort (see below).
//
// Wiping is best-effort, not a guarantee. It clears exactly the slice passed in; it cannot
// reach copies already produced by string conversions, the garbage collector's relocation,
// the OS, or expanded cipher key schedules (for example the AES round keys inside a
// cipher.Block). Callers should still minimize the number of secret copies they create.
//
// Security Rationale:
// Go strings are immutable byte slices managed by the garbage collector and cannot be zeroed in memory;
// string credentials may persist across heap copies or memory dumps. Whenever handling high-sensitivity
// secrets (passwords, encryption keys, decrypted plaintexts), callers should handle them as []byte
// and wipe them immediately after use:
//
//	pwdBytes := readPassword()
//	defer cryptoutil.ZeroBytes(pwdBytes)
//	hash, err := hasher.Hash(pwdBytes)
func ZeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
	if len(b) > 0 {
		runtime.KeepAlive(&b[0])
	}
}
