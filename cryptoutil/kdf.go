package cryptoutil

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"io"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
	"golang.org/x/crypto/scrypt"
)

// validateHKDFHash rejects hash constructors whose digest size identifies a
// deprecated or broken algorithm: MD5 (16 bytes) and SHA-1/RIPEMD-160 (20 bytes).
// HKDF is therefore restricted to the SHA-2 family, matching ValidateSignatureHash
// and the HMAC hashers instead of silently deriving keys with a weak hash.
func validateHKDFHash(h hash.Hash) error {
	switch h.Size() {
	case 16, 20:
		return sentinelf(ErrInvalidParameter, "HKDF hash %T has digest size %d bytes; use a SHA-2 hash such as SHA-256 or SHA-512", h, h.Size())
	}
	return nil
}

// HKDF derives keyLen bytes from a secret using the HMAC-based Extract-and-Expand Key
// Derivation Function (HKDF) specified in RFC 5869.
//
// Parameters:
//   - hashFunc: the HMAC hash constructor. The SHA-2 family is supported (e.g. sha256.New,
//     sha512.New); MD5 and SHA-1 (digest sizes 16 and 20 bytes) are rejected with
//     ErrInvalidParameter.
//   - secret: input keying material (IKM).
//   - salt: optional salt value (a non-secret random value); if nil or empty, a string of
//     hash.Size() zeros is used according to RFC 5869 Section 2.2.
//   - info: optional context and application-specific information (can be nil or empty).
//   - keyLen: length of output keying material (OKM) in bytes. Must satisfy 1 <= keyLen <= 255 * hash.Size().
func HKDF(hashFunc func() hash.Hash, secret, salt, info []byte, keyLen int) ([]byte, error) {
	if hashFunc == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash function cannot be nil")
	}
	h := hashFunc()
	if h == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash constructor returned nil")
	}
	if err := validateHKDFHash(h); err != nil {
		return nil, err
	}
	if keyLen <= 0 {
		return nil, sentinelf(ErrInvalidKeySize, "key length must be greater than 0, got %d", keyLen)
	}

	maxLen := 255 * h.Size()
	if keyLen > maxLen {
		return nil, sentinelf(ErrInvalidKeySize, "requested key length %d exceeds HKDF maximum of %d bytes (255 * %d)", keyLen, maxLen, h.Size())
	}

	reader := hkdf.New(hashFunc, secret, salt, info)
	out := make([]byte, keyLen)
	if _, err := io.ReadFull(reader, out); err != nil {
		return nil, wrapIf(err, "failed to read HKDF stream")
	}

	return out, nil
}

// HKDFSHA256 performs one-shot HKDF key derivation using HMAC-SHA256 (RFC 5869).
func HKDFSHA256(secret, salt, info []byte, keyLen int) ([]byte, error) {
	return HKDF(sha256.New, secret, salt, info, keyLen)
}

// HKDFSHA512 performs one-shot HKDF key derivation using HMAC-SHA512 (RFC 5869).
func HKDFSHA512(secret, salt, info []byte, keyLen int) ([]byte, error) {
	return HKDF(sha512.New, secret, salt, info, keyLen)
}

// HKDFExtract performs the extract step of HKDF (RFC 5869 Section 2.2), returning
// a pseudorandom key (PRK) of length hash.Size().
// If salt is nil or empty, RFC 5869 mandates using a string of hash.Size() zeros.
// The hash constructor is subject to the same SHA-2 policy as HKDF.
func HKDFExtract(hashFunc func() hash.Hash, secret, salt []byte) ([]byte, error) {
	if hashFunc == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash function cannot be nil")
	}
	h := hashFunc()
	if h == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash constructor returned nil")
	}
	if err := validateHKDFHash(h); err != nil {
		return nil, err
	}

	prk := hkdf.Extract(hashFunc, secret, salt)
	return prk, nil
}

// HKDFExpand performs the expand step of HKDF (RFC 5869 Section 2.3), expanding
// a pseudorandom key (PRK) of at least hash.Size() bytes into keyLen bytes of
// output keying material (OKM).
// The hash constructor is subject to the same SHA-2 policy as HKDF.
func HKDFExpand(hashFunc func() hash.Hash, prk, info []byte, keyLen int) ([]byte, error) {
	if hashFunc == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash function cannot be nil")
	}
	h := hashFunc()
	if h == nil {
		return nil, sentinelf(ErrInvalidParameter, "hash constructor returned nil")
	}
	if err := validateHKDFHash(h); err != nil {
		return nil, err
	}
	if keyLen <= 0 {
		return nil, sentinelf(ErrInvalidKeySize, "key length must be greater than 0, got %d", keyLen)
	}

	maxLen := 255 * h.Size()
	if keyLen > maxLen {
		return nil, sentinelf(ErrInvalidKeySize, "requested key length %d exceeds HKDF maximum of %d bytes (255 * %d)", keyLen, maxLen, h.Size())
	}

	if len(prk) < h.Size() {
		return nil, sentinelf(ErrInvalidKeySize, "PRK length %d is less than hash size %d", len(prk), h.Size())
	}

	reader := hkdf.Expand(hashFunc, prk, info)
	out := make([]byte, keyLen)
	if _, err := io.ReadFull(reader, out); err != nil {
		return nil, wrapIf(err, "failed to read HKDF expand stream")
	}

	return out, nil
}

// HKDFExpandSHA256 expands a PRK into keyLen bytes of OKM using HMAC-SHA256.
func HKDFExpandSHA256(prk, info []byte, keyLen int) ([]byte, error) {
	return HKDFExpand(sha256.New, prk, info, keyLen)
}

// DeriveSubkeyHKDF derives an application or session subkey from a master key using HKDF-SHA256.
// If subkeyLen <= 0, 32 bytes (standard key size for AES-256 and XChaCha20-Poly1305) is derived by default.
func DeriveSubkeyHKDF(masterKey, salt, info []byte, subkeyLen int) ([]byte, error) {
	if len(masterKey) == 0 {
		return nil, sentinelf(ErrEmptyKey, "master key cannot be empty")
	}
	if subkeyLen <= 0 {
		subkeyLen = 32
	}
	return HKDFSHA256(masterKey, salt, info, subkeyLen)
}

const (
	defaultScryptSaltLen = 16
	defaultScryptN       = 32768 // 2^15
	defaultScryptR       = 8
	defaultScryptP       = 1
	defaultDerivedKeyLen = 32 // AES-256
	minDerivedKeyLen     = 16
	maxDerivedKeyLen     = 1024
	// minKDFSaltLen is the smallest salt accepted by key derivation. Eight bytes
	// matches the Argon2id minimum and keeps salts unambiguous even for short
	// password-derived keys.
	minKDFSaltLen = 8
)

// KeyManager manages cryptographic keys and key derivation.
type KeyManager struct {
	saltLen int
	// Scrypt parameters
	n int
	r int
	p int
	// Derived key length
	keyLen int
	// Argon2id parameters
	argon2Memory  uint32
	argon2Time    uint32
	argon2Threads uint8
}

// NewKeyManager creates a KeyManager instance with standard default parameters (32-byte key for AES-256).
func NewKeyManager() *KeyManager {
	return &KeyManager{
		saltLen:       defaultScryptSaltLen,
		n:             defaultScryptN,
		r:             defaultScryptR,
		p:             defaultScryptP,
		keyLen:        defaultDerivedKeyLen,
		argon2Memory:  DefaultArgon2Memory,
		argon2Time:    DefaultArgon2Time,
		argon2Threads: DefaultArgon2Threads,
	}
}

// NewKeyManagerWithParams creates a KeyManager instance with custom scrypt parameters.
// The parameters are validated immediately: out-of-range or inconsistent values return
// ErrInvalidParameter or ErrInvalidKeySize rather than producing a manager that fails on
// first use.
func NewKeyManagerWithParams(saltLen, n, r, p, keyLen int) (*KeyManager, error) {
	km := &KeyManager{
		saltLen:       saltLen,
		n:             n,
		r:             r,
		p:             p,
		keyLen:        keyLen,
		argon2Memory:  DefaultArgon2Memory,
		argon2Time:    DefaultArgon2Time,
		argon2Threads: DefaultArgon2Threads,
	}
	if err := km.Validate(); err != nil {
		return nil, err
	}
	return km, nil
}

// NewKeyManagerWithArgon2Params creates a KeyManager instance with custom Argon2id parameters.
func NewKeyManagerWithArgon2Params(saltLen int, memory, time uint32, threads uint8, keyLen int) (*KeyManager, error) {
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return nil, sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable range [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return nil, sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable range [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return nil, sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable range [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if keyLen < 16 || keyLen > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidKeySize, "key length %d out of acceptable range [16, %d]", keyLen, MaxArgon2MaterialLen)
	}
	if saltLen < 8 || saltLen > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "salt length %d out of acceptable range [8, %d]", saltLen, MaxArgon2MaterialLen)
	}

	return &KeyManager{
		saltLen:       saltLen,
		n:             32768,
		r:             8,
		p:             1,
		keyLen:        keyLen,
		argon2Memory:  memory,
		argon2Time:    time,
		argon2Threads: threads,
	}, nil
}

// Validate reports whether the KeyManager's parameters are usable by the scrypt and
// Argon2id derivation paths. Constructors validate their parameters, so Validate is only
// a safety net for a KeyManager assembled as a struct literal. A zero-value KeyManager
// validates successfully because every derivation path maps zero values to the package
// defaults.
func (km *KeyManager) Validate() error {
	if km == nil {
		return sentinelf(ErrInvalidParameter, "key manager cannot be nil")
	}
	if _, _, _, _, _, err := km.scryptParams(); err != nil {
		return err
	}
	if _, _, _, _, _, err := km.argon2Params(); err != nil {
		return err
	}
	return nil
}

// scryptParams resolves and validates the scrypt parameters.
// A zero-value KeyManager (all fields unset) is mapped to the package defaults instead of
// deriving an empty key, while partially initialized or out-of-range configurations return
// an explicit error rather than panicking deep inside scrypt.
func (km *KeyManager) scryptParams() (saltLen, n, r, p, keyLen int, err error) {
	if km == nil {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "key manager cannot be nil")
	}
	if km.saltLen == 0 && km.n == 0 && km.r == 0 && km.p == 0 && km.keyLen == 0 {
		return defaultScryptSaltLen, defaultScryptN, defaultScryptR, defaultScryptP, defaultDerivedKeyLen, nil
	}

	saltLen, n, r, p, keyLen = km.saltLen, km.n, km.r, km.p, km.keyLen
	if saltLen < 8 || saltLen > MaxScryptMaterialLen {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "scrypt salt length %d out of acceptable range [8, %d]", saltLen, MaxScryptMaterialLen)
	}
	if n <= 1 || n&(n-1) != 0 || n > MaxScryptCostN {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "scrypt cost N %d must be a power of two in [2, %d]", n, MaxScryptCostN)
	}
	if r < 1 || r > MaxScryptR {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "scrypt block size r %d out of acceptable range [1, %d]", r, MaxScryptR)
	}
	if p < 1 || p > MaxScryptP {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "scrypt parallelism p %d out of acceptable range [1, %d]", p, MaxScryptP)
	}
	if keyLen < minDerivedKeyLen || keyLen > maxDerivedKeyLen {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "derived key length %d out of acceptable range [%d, %d]", keyLen, minDerivedKeyLen, maxDerivedKeyLen)
	}
	if mem := int64(128) * int64(n) * int64(r); mem > MaxScryptMemoryLimit {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "scrypt memory requirement (%d bytes) exceeds safety limit (%d bytes)", mem, MaxScryptMemoryLimit)
	}

	return saltLen, n, r, p, keyLen, nil
}

// argon2Params resolves and validates the Argon2id parameters, applying defaults to a zero-value
// KeyManager and rejecting out-of-range values with an error instead of panicking.
func (km *KeyManager) argon2Params() (saltLen int, memory, timeCost uint32, threads uint8, keyLen int, err error) {
	if km == nil {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "key manager cannot be nil")
	}
	if km.saltLen == 0 && km.argon2Memory == 0 && km.argon2Time == 0 && km.argon2Threads == 0 && km.keyLen == 0 {
		return DefaultArgon2SaltLen, DefaultArgon2Memory, DefaultArgon2Time, DefaultArgon2Threads, int(DefaultArgon2KeyLen), nil
	}

	saltLen, memory, timeCost, threads, keyLen = km.saltLen, km.argon2Memory, km.argon2Time, km.argon2Threads, km.keyLen
	if saltLen < 8 || saltLen > MaxArgon2MaterialLen {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "argon2 salt length %d out of acceptable range [8, %d]", saltLen, MaxArgon2MaterialLen)
	}
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable range [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if timeCost < MinArgon2Time || timeCost > MaxArgon2Time {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable range [%d, %d]", timeCost, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable range [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if keyLen < minDerivedKeyLen || keyLen > maxDerivedKeyLen {
		return 0, 0, 0, 0, 0, sentinelf(ErrInvalidParameter, "derived key length %d out of acceptable range [%d, %d]", keyLen, minDerivedKeyLen, maxDerivedKeyLen)
	}

	return saltLen, memory, timeCost, threads, keyLen, nil
}

// DeriveKeyFromBytes derives a cryptographic key from a byte-slice password and an existing salt.
// Callers can pass byte slices that can be securely sanitized with ZeroBytes immediately after invocation.
// Salt must be between 8 and MaxScryptMaterialLen (1024) bytes so the derived key can be
// reproduced and the input matches the manager's own salt-size policy.
func (km *KeyManager) DeriveKeyFromBytes(password, salt []byte) ([]byte, error) {
	if len(salt) < minKDFSaltLen || len(salt) > MaxScryptMaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "scrypt salt length %d out of acceptable range [%d, %d]", len(salt), minKDFSaltLen, MaxScryptMaterialLen)
	}

	_, n, r, p, keyLen, err := km.scryptParams()
	if err != nil {
		return nil, err
	}

	key, err := scrypt.Key(password, salt, n, r, p, keyLen)
	if err != nil {
		return nil, wrapIf(err, "failed to derive key")
	}

	return key, nil
}

// DeriveKeyWithNewSaltFromBytes generates a fresh cryptographically random salt and derives a key
// from a byte-slice password. Callers can wipe the password byte slice with ZeroBytes after invocation.
// Returns both the derived key and the generated salt.
func (km *KeyManager) DeriveKeyWithNewSaltFromBytes(password []byte) ([]byte, []byte, error) {
	saltLen, n, r, p, keyLen, err := km.scryptParams()
	if err != nil {
		return nil, nil, err
	}

	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, nil, wrapIf(err, "failed to generate random salt")
	}

	key, err := scrypt.Key(password, salt, n, r, p, keyLen)
	if err != nil {
		return nil, nil, wrapIf(err, "failed to derive key")
	}

	return key, salt, nil
}

// DeriveKey derives a cryptographic key from a password string and an existing salt.
// Note: Go strings are immutable and cannot be wiped in memory; prefer DeriveKeyFromBytes
// when handling high-sensitivity credentials.
func (km *KeyManager) DeriveKey(password string, salt []byte) ([]byte, error) {
	return km.DeriveKeyFromBytes([]byte(password), salt)
}

// DeriveKeyWithNewSalt generates a fresh cryptographically random salt and derives a key from password.
// Note: Go strings are immutable and cannot be wiped in memory; prefer DeriveKeyWithNewSaltFromBytes
// when handling high-sensitivity credentials.
func (km *KeyManager) DeriveKeyWithNewSalt(password string) ([]byte, []byte, error) {
	return km.DeriveKeyWithNewSaltFromBytes([]byte(password))
}

// DeriveKeyArgon2idFromBytes derives a cryptographic key from a byte-slice password and an existing salt
// using Argon2id (RFC 9106 / PHC winner).
// Salt must be between 8 and MaxArgon2MaterialLen (1024) bytes so the derived key can be
// reproduced. Callers can wipe the password byte slice with ZeroBytes after invocation.
func (km *KeyManager) DeriveKeyArgon2idFromBytes(password, salt []byte) ([]byte, error) {
	if len(salt) < minKDFSaltLen || len(salt) > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "argon2 salt length %d out of acceptable range [%d, %d]", len(salt), minKDFSaltLen, MaxArgon2MaterialLen)
	}

	_, memory, timeCost, threads, keyLen, err := km.argon2Params()
	if err != nil {
		return nil, err
	}

	// #nosec G115 -- argon2Params bounds keyLen to [minDerivedKeyLen, maxDerivedKeyLen] ⊆ [16, 1024].
	key := argon2.IDKey(password, salt, timeCost, memory, threads, uint32(keyLen))
	return key, nil
}

// DeriveKeyArgon2idWithNewSaltFromBytes generates a fresh cryptographically random salt and derives a key
// using Argon2id (RFC 9106). Callers can wipe the password byte slice with ZeroBytes after invocation.
// Returns both the derived key and the generated salt.
func (km *KeyManager) DeriveKeyArgon2idWithNewSaltFromBytes(password []byte) ([]byte, []byte, error) {
	saltLen, _, _, _, _, err := km.argon2Params()
	if err != nil {
		return nil, nil, err
	}

	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, nil, wrapIf(err, "failed to generate random salt")
	}

	key, err := km.DeriveKeyArgon2idFromBytes(password, salt)
	if err != nil {
		return nil, nil, err
	}

	return key, salt, nil
}

// DeriveKeyArgon2id derives a cryptographic key from a password string and an existing salt using Argon2id.
// Note: Go strings are immutable and cannot be wiped in memory; prefer DeriveKeyArgon2idFromBytes
// when handling high-sensitivity credentials.
func (km *KeyManager) DeriveKeyArgon2id(password string, salt []byte) ([]byte, error) {
	return km.DeriveKeyArgon2idFromBytes([]byte(password), salt)
}

// DeriveKeyArgon2idWithNewSalt generates a fresh cryptographically random salt and derives a key
// from a password string using Argon2id.
// Note: Go strings are immutable and cannot be wiped in memory; prefer DeriveKeyArgon2idWithNewSaltFromBytes
// when handling high-sensitivity credentials.
func (km *KeyManager) DeriveKeyArgon2idWithNewSalt(password string) ([]byte, []byte, error) {
	return km.DeriveKeyArgon2idWithNewSaltFromBytes([]byte(password))
}

// DeriveKeyArgon2id is a package-level helper to derive a key from password and salt with custom Argon2id parameters.
// Parameters are validated against the same DoS bounds as NewKeyManagerWithArgon2Params.
func DeriveKeyArgon2id(password, salt []byte, memory, time uint32, threads uint8, keyLen uint32) ([]byte, error) {
	if len(salt) < minKDFSaltLen || len(salt) > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "argon2 salt length %d out of acceptable range [%d, %d]", len(salt), minKDFSaltLen, MaxArgon2MaterialLen)
	}
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return nil, sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable range [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return nil, sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable range [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return nil, sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable range [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if keyLen < minDerivedKeyLen || keyLen > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidKeySize, "derived key length %d out of acceptable range [%d, %d]", keyLen, minDerivedKeyLen, MaxArgon2MaterialLen)
	}
	return argon2.IDKey(password, salt, time, memory, threads, keyLen), nil
}

// DeriveSubkeyHKDF derives an ephemeral subkey from a master key using HKDF-SHA256 (RFC 5869).
// If subkeyLen <= 0, KeyManager's default keyLen (32 bytes) is used; a zero-value KeyManager
// falls back to 32 bytes as well.
func (km *KeyManager) DeriveSubkeyHKDF(masterKey, salt, info []byte, subkeyLen int) ([]byte, error) {
	if len(masterKey) == 0 {
		return nil, sentinelf(ErrEmptyKey, "master key cannot be empty")
	}
	if subkeyLen <= 0 {
		subkeyLen = defaultDerivedKeyLen
		if km != nil && km.keyLen > 0 {
			subkeyLen = km.keyLen
		}
	}
	if subkeyLen < minDerivedKeyLen || subkeyLen > maxDerivedKeyLen {
		return nil, sentinelf(ErrInvalidKeySize, "subkey length %d out of acceptable range [%d, %d]", subkeyLen, minDerivedKeyLen, maxDerivedKeyLen)
	}
	return HKDFSHA256(masterKey, salt, info, subkeyLen)
}

// GenerateRandomKey generates a random key of default keyLen.
// A zero-value KeyManager yields a 32-byte key.
func (km *KeyManager) GenerateRandomKey() ([]byte, error) {
	keyLen := defaultDerivedKeyLen
	if km != nil && km.keyLen > 0 {
		keyLen = km.keyLen
	}
	if keyLen < minDerivedKeyLen || keyLen > maxDerivedKeyLen {
		return nil, sentinelf(ErrInvalidKeySize, "key length %d out of acceptable range [%d, %d]", keyLen, minDerivedKeyLen, maxDerivedKeyLen)
	}
	return GenerateRandomKeyWithSize(keyLen)
}

// GenerateRandomKeyWithSize generates a random key of the specified size.
// The size must be within [minDerivedKeyLen, maxDerivedKeyLen]; a key shorter
// than minDerivedKeyLen (16 bytes) is not suitable for AES or HMAC and is
// rejected instead of silently producing weak key material.
func GenerateRandomKeyWithSize(size int) ([]byte, error) {
	if size < minDerivedKeyLen || size > maxDerivedKeyLen {
		return nil, sentinelf(ErrInvalidKeySize, "key length %d out of acceptable range [%d, %d]", size, minDerivedKeyLen, maxDerivedKeyLen)
	}
	return GenerateRandomBytes(size)
}

// KeyToBase64 converts a key to a standard base64 string.
func KeyToBase64(key []byte) string {
	return EncodeBase64(key)
}

// KeyFromBase64 parses a key from a standard base64 string.
func KeyFromBase64(keyStr string) ([]byte, error) {
	return DecodeBase64(keyStr)
}

// KeyToHex converts a key to a hex string.
func KeyToHex(key []byte) string {
	return EncodeHex(key)
}

// KeyFromHex parses a key from a hex string.
func KeyFromHex(keyStr string) ([]byte, error) {
	return DecodeHex(keyStr)
}

// ValidateKeySize validates whether the key size is suitable for the specified algorithm.
func ValidateKeySize(key []byte, algorithm string) error {
	size := len(key)
	algo := strings.ToLower(algorithm)
	switch algo {
	case "aes", "aes-128", "aes-192", "aes-256",
		"hmac", "hmac-sha256", "hmac-sha512",
		"xchacha20-poly1305", "chacha20poly1305", "xchacha20":
	default:
		return sentinelf(ErrUnsupportedAlgorithm, "unsupported algorithm: %s", algorithm)
	}
	if size == 0 {
		return sentinelf(ErrEmptyKey, "key material must not be empty (algorithm %s)", algorithm)
	}
	switch algo {
	case "aes":
		if size != 16 && size != 24 && size != 32 {
			return sentinelf(ErrInvalidKeySize, "AES key size must be 16, 24, or 32 bytes, got %d", size)
		}
	case "aes-128":
		if size != 16 {
			return sentinelf(ErrInvalidKeySize, "AES-128 key size must be exactly 16 bytes, got %d", size)
		}
	case "aes-192":
		if size != 24 {
			return sentinelf(ErrInvalidKeySize, "AES-192 key size must be exactly 24 bytes, got %d", size)
		}
	case "aes-256":
		if size != 32 {
			return sentinelf(ErrInvalidKeySize, "AES-256 key size must be exactly 32 bytes, got %d", size)
		}
	case "hmac", "hmac-sha256":
		if size < 16 {
			return sentinelf(ErrInvalidKeySize, "HMAC key size too small: minimum 16 bytes recommended, got %d", size)
		}
	case "hmac-sha512":
		if size < 32 {
			return sentinelf(ErrInvalidKeySize, "HMAC-SHA512 key size too small: minimum 32 bytes recommended, got %d", size)
		}
	case "xchacha20-poly1305", "chacha20poly1305", "xchacha20":
		if size != chacha20poly1305.KeySize {
			return sentinelf(ErrInvalidKeySize, "XChaCha20-Poly1305 key size must be exactly %d bytes, got %d", chacha20poly1305.KeySize, size)
		}
	default:
		return sentinelf(ErrUnsupportedAlgorithm, "unsupported algorithm: %s", algorithm)
	}
	return nil
}
