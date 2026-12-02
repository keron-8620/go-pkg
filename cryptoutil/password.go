package cryptoutil

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	"emperror.dev/errors"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

const (
	passwordLowerChars   = "abcdefghijkmnopqrstuvwxyz"
	passwordUpperChars   = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	passwordDigitChars   = "23456789"
	passwordSymbolChars  = "!@#$%^&*()-_=+[]{}"
	passwordAllChars     = passwordLowerChars + passwordUpperChars + passwordDigitChars + passwordSymbolChars
	minGeneratedPassword = 12
)

// GeneratePassword returns a cryptographically random password that satisfies
// the strictest built-in password policy (level 3): it always contains at
// least one lowercase letter, one uppercase letter, one digit and one symbol.
// It is used by the admin bootstrap command so operators never have to invent
// (or reuse) an initial credential.
func GeneratePassword(length int) (string, error) {
	if length < minGeneratedPassword {
		return "", errors.Errorf("generated password length must be at least %d, got %d", minGeneratedPassword, length)
	}

	// Guarantee one character of each class, then fill the remainder from the
	// full alphabet and shuffle so the mandatory characters are not positional.
	result := make([]byte, 0, length)
	for _, class := range []string{passwordLowerChars, passwordUpperChars, passwordDigitChars, passwordSymbolChars} {
		ch, err := randomChar(class)
		if err != nil {
			return "", err
		}
		result = append(result, ch)
	}
	for len(result) < length {
		ch, err := randomChar(passwordAllChars)
		if err != nil {
			return "", err
		}
		result = append(result, ch)
	}
	if err := shuffleBytes(result); err != nil {
		return "", err
	}
	return string(result), nil
}

func randomChar(alphabet string) (byte, error) {
	if alphabet == "" {
		return 0, errors.New("empty alphabet")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
	if err != nil {
		return 0, errors.WrapIf(err, "generate random character")
	}
	return alphabet[n.Int64()], nil
}

func shuffleBytes(buf []byte) error {
	for i := len(buf) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return errors.WrapIf(err, "shuffle password")
		}
		j := int(n.Int64())
		buf[i], buf[j] = buf[j], buf[i]
	}
	return nil
}

// BcryptHasher implements password hashing using bcrypt.
//
// Memory Sanitization Note:
// Go strings are immutable and cannot be safely wiped from memory. For sensitive credentials,
// prefer using Hash([]byte) and Verify([]byte, []byte), wiping the password byte slice with
// ZeroBytes() immediately after use.
type BcryptHasher struct {
	cost int
}

// NewBcryptHasher creates a BcryptHasher instance with the specified cost (defaults to bcrypt.DefaultCost if 0).
// Costs outside [bcrypt.MinCost, bcrypt.MaxCost] are rejected at Hash time with an error.
func NewBcryptHasher(cost int) *BcryptHasher {
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}
	return &BcryptHasher{cost: cost}
}

// Hash hashes the input byte slice using bcrypt.
func (h *BcryptHasher) Hash(data []byte) ([]byte, error) {
	if h == nil {
		return nil, errors.New("nil BcryptHasher")
	}
	if h.cost < bcrypt.MinCost || h.cost > bcrypt.MaxCost {
		return nil, errors.Errorf("invalid bcrypt cost %d: must be within [%d, %d]", h.cost, bcrypt.MinCost, bcrypt.MaxCost)
	}
	hashed, err := bcrypt.GenerateFromPassword(data, h.cost)
	if err != nil {
		return nil, errors.WrapIf(err, "failed to generate bcrypt hash")
	}
	return hashed, nil
}

// Verify checks whether data matches the bcrypt hash.
func (h *BcryptHasher) Verify(data, hash []byte) (bool, error) {
	err := bcrypt.CompareHashAndPassword(hash, data)
	if err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, nil
		}
		return false, errors.WrapIf(err, "invalid bcrypt hash format")
	}
	return true, nil
}

// HashString hashes a password string using bcrypt.
func (h *BcryptHasher) HashString(password string) (string, error) {
	hashed, err := h.Hash([]byte(password))
	if err != nil {
		return "", err
	}
	return string(hashed), nil
}

// VerifyString checks whether a password string matches a bcrypt hash string.
func (h *BcryptHasher) VerifyString(password, hash string) (bool, error) {
	return h.Verify([]byte(password), []byte(hash))
}

const (
	// MaxScryptCostN defines the maximum allowable N parameter (2^20) for scrypt verification to prevent DoS.
	MaxScryptCostN = 1 << 20
	// MaxScryptR defines the maximum allowable r parameter for scrypt verification.
	MaxScryptR = 16
	// MaxScryptP defines the maximum allowable p parameter for scrypt verification.
	MaxScryptP = 16
	// MaxScryptMaterialLen defines the maximum salt or hash byte length to prevent allocation DoS.
	MaxScryptMaterialLen = 1024
	// MaxScryptMemoryLimit defines the maximum allowable memory consumption (128 MiB) for scrypt verification.
	// Memory cost for scrypt is approximately 128 * N * r bytes.
	MaxScryptMemoryLimit int64 = 128 * 1024 * 1024
)

// ScryptHasher implements scrypt password hashing using standard PHC string format.
// Formatted hash: $scrypt$ln=<ln>,r=<r>,p=<p>$<salt-b64>$<hash-b64>
type ScryptHasher struct {
	saltLen int
	n       int
	r       int
	p       int
	keyLen  int
}

// NewScryptHasher creates a ScryptHasher with recommended defaults (N=32768, r=8, p=1, keyLen=32).
func NewScryptHasher() *ScryptHasher {
	return &ScryptHasher{
		saltLen: 16,
		n:       32768, // 2^15
		r:       8,
		p:       1,
		keyLen:  32,
	}
}

// NewScryptHasherWithParams creates a ScryptHasher with custom parameters.
func NewScryptHasherWithParams(saltLen, n, r, p, keyLen int) *ScryptHasher {
	return &ScryptHasher{
		saltLen: saltLen,
		n:       n,
		r:       r,
		p:       p,
		keyLen:  keyLen,
	}
}

// validateParams checks hasher parameters against the same safe bounds used for verification,
// preventing accidental over-allocation or hangs during hashing.
func (h *ScryptHasher) validateParams() error {
	if h == nil {
		return errors.New("nil ScryptHasher")
	}
	if h.saltLen < 8 || h.saltLen > MaxScryptMaterialLen {
		return errors.Errorf("scrypt salt length %d out of acceptable range [8, %d]", h.saltLen, MaxScryptMaterialLen)
	}
	if h.n < 2 || h.n > MaxScryptCostN || h.n&(h.n-1) != 0 {
		return errors.Errorf("scrypt N %d must be a power of two within [2, %d]", h.n, MaxScryptCostN)
	}
	if h.r < 1 || h.r > MaxScryptR {
		return errors.Errorf("scrypt r %d out of acceptable range [1, %d]", h.r, MaxScryptR)
	}
	if h.p < 1 || h.p > MaxScryptP {
		return errors.Errorf("scrypt p %d out of acceptable range [1, %d]", h.p, MaxScryptP)
	}
	if h.keyLen < 16 || h.keyLen > MaxScryptMaterialLen {
		return errors.Errorf("scrypt key length %d out of acceptable range [16, %d]", h.keyLen, MaxScryptMaterialLen)
	}
	if int64(128)*int64(h.n)*int64(h.r) > MaxScryptMemoryLimit {
		return errors.Errorf("scrypt parameters exceed memory limit (128*N*r > %d bytes)", MaxScryptMemoryLimit)
	}
	return nil
}

// Hash hashes the input byte slice using scrypt and returns the PHC-formatted hash bytes.
// Callers can pass byte slices directly and sanitize them with ZeroBytes() immediately after use.
func (h *ScryptHasher) Hash(data []byte) ([]byte, error) {
	if err := h.validateParams(); err != nil {
		return nil, err
	}
	salt := make([]byte, h.saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, errors.WrapIf(err, "failed to generate salt")
	}

	hash, err := scrypt.Key(data, salt, h.n, h.r, h.p, h.keyLen)
	if err != nil {
		return nil, errors.WrapIf(err, "failed to derive scrypt key")
	}

	ln := int(math.Round(math.Log2(float64(h.n))))
	saltB64 := base64.RawStdEncoding.EncodeToString(salt)
	hashB64 := base64.RawStdEncoding.EncodeToString(hash)

	phc := fmt.Sprintf("$scrypt$ln=%d,r=%d,p=%d$%s$%s", ln, h.r, h.p, saltB64, hashB64)
	return []byte(phc), nil
}

// Verify verifies whether byte-slice data matches the PHC-formatted hash bytes.
// Callers can pass byte slices directly and sanitize them with ZeroBytes() after use.
func (h *ScryptHasher) Verify(data, hash []byte) (bool, error) {
	return h.VerifyBytes(data, hash)
}

// HashString hashes a password string and returns a self-describing PHC string.
// Note: Go strings are immutable and cannot be zeroed in memory; prefer Hash([]byte)
// for high-sensitivity credentials.
func (h *ScryptHasher) HashString(password string) (string, error) {
	res, err := h.Hash([]byte(password))
	if err != nil {
		return "", err
	}
	return string(res), nil
}

// VerifyBytes verifies whether byte-slice data matches the formatted scrypt hash bytes.
func (h *ScryptHasher) VerifyBytes(data, hashBytes []byte) (bool, error) {
	return h.VerifyString(string(data), string(hashBytes))
}

// VerifyString checks whether a password matches the formatted scrypt hash.
// It parses n, r, p, and salt from the hash itself, allowing parameter upgrades over time.
func (h *ScryptHasher) VerifyString(password, hashStr string) (bool, error) {
	hashStr = strings.TrimSpace(hashStr)

	// Check for standard PHC format: $scrypt$ln=<ln>,r=<r>,p=<p>$<salt>$<hash>
	if strings.HasPrefix(hashStr, "$scrypt$") {
		parts := strings.Split(hashStr, "$")
		// parts: ["", "scrypt", "ln=..,r=..,p=..", "<salt>", "<hash>"]
		if len(parts) != 5 {
			return false, errors.New("invalid scrypt PHC format")
		}

		params := strings.Split(parts[2], ",")
		var n, r, p int
		for _, param := range params {
			kv := strings.SplitN(param, "=", 2)
			if len(kv) != 2 {
				return false, errors.Errorf("malformed scrypt parameter: %s", param)
			}
			val, err := strconv.Atoi(kv[1])
			if err != nil {
				return false, errors.WrapIf(err, "invalid parameter integer value")
			}
			switch kv[0] {
			case "ln":
				if val < 1 || val > 20 {
					return false, errors.New("scrypt ln must be between 1 and 20")
				}
				n = 1 << uint(val)
			case "n":
				n = val
			case "r":
				r = val
			case "p":
				p = val
			}
		}

		if n <= 1 || (n&(n-1)) != 0 || n > MaxScryptCostN || r <= 0 || r > MaxScryptR || p <= 0 || p > MaxScryptP {
			return false, errors.New("scrypt parameters exceed acceptable safety limits or are invalid")
		}

		mem := int64(128) * int64(n) * int64(r)
		if mem > MaxScryptMemoryLimit {
			return false, errors.Errorf("scrypt memory requirement (%d bytes) exceeds safety limit (%d bytes)", mem, MaxScryptMemoryLimit)
		}

		salt, err := base64.RawStdEncoding.DecodeString(parts[3])
		if err != nil {
			// Fallback to standard base64 if padded
			salt, err = base64.StdEncoding.DecodeString(parts[3])
			if err != nil {
				return false, errors.WrapIf(err, "failed to decode scrypt salt")
			}
		}

		expectedHash, err := base64.RawStdEncoding.DecodeString(parts[4])
		if err != nil {
			expectedHash, err = base64.StdEncoding.DecodeString(parts[4])
			if err != nil {
				return false, errors.WrapIf(err, "failed to decode scrypt hash")
			}
		}

		if len(salt) == 0 || len(salt) > MaxScryptMaterialLen || len(expectedHash) == 0 || len(expectedHash) > MaxScryptMaterialLen {
			return false, errors.New("scrypt salt or hash length is invalid or exceeds safety limits")
		}

		derived, err := scrypt.Key([]byte(password), salt, n, r, p, len(expectedHash))
		if err != nil {
			return false, errors.WrapIf(err, "failed to derive scrypt key during verification")
		}

		return subtle.ConstantTimeCompare(derived, expectedHash) == 1, nil
	}

	// Legacy format fallback: base64(salt || hash)
	hashBytes, err := base64.StdEncoding.DecodeString(hashStr)
	if err != nil {
		return false, errors.WrapIf(err, "failed to decode hash")
	}

	if len(hashBytes) <= h.saltLen || len(hashBytes) > MaxScryptMaterialLen*2 {
		return false, errors.New("invalid hash length for legacy format")
	}

	salt := hashBytes[:h.saltLen]
	expectedHash := hashBytes[h.saltLen:]

	computed, err := scrypt.Key([]byte(password), salt, h.n, h.r, h.p, len(expectedHash))
	if err != nil {
		return false, errors.WrapIf(err, "failed to derive scrypt key")
	}

	return subtle.ConstantTimeCompare(computed, expectedHash) == 1, nil
}

const (
	// DefaultArgon2Memory is the default memory cost (64 MiB in KiB) recommended by RFC 9106.
	DefaultArgon2Memory uint32 = 64 * 1024
	// DefaultArgon2Time is the default iteration count recommended by RFC 9106.
	DefaultArgon2Time uint32 = 3
	// DefaultArgon2Threads is the default parallelism degree recommended by RFC 9106.
	DefaultArgon2Threads uint8 = 4
	// DefaultArgon2KeyLen is the default derived key length (32 bytes / 256 bits).
	DefaultArgon2KeyLen uint32 = 32
	// DefaultArgon2SaltLen is the default salt length (16 bytes / 128 bits).
	DefaultArgon2SaltLen int = 16

	// MaxArgon2Memory defines the maximum allowable memory cost (256 MiB in KiB) to prevent memory DoS.
	MaxArgon2Memory uint32 = 256 * 1024
	// MinArgon2Memory defines the minimum allowable memory cost (1 MiB in KiB).
	MinArgon2Memory uint32 = 1024
	// MaxArgon2Time defines the maximum allowable iterations to prevent CPU DoS.
	MaxArgon2Time uint32 = 10
	// MinArgon2Time defines the minimum allowable iteration count.
	MinArgon2Time uint32 = 1
	// MaxArgon2Threads defines the maximum allowable thread count.
	MaxArgon2Threads uint8 = 16
	// MinArgon2Threads defines the minimum allowable thread count.
	MinArgon2Threads uint8 = 1
	// MaxArgon2MaterialLen defines the maximum allowable length of salt or hash material.
	MaxArgon2MaterialLen = 1024
)

// Argon2idHasher implements password hashing using the Argon2id algorithm (RFC 9106),
// the winner of the Password Hashing Competition (PHC).
//
// Formatted hash: $argon2id$v=19$m=<memory>,t=<time>,p=<threads>$<salt-b64>$<hash-b64>
//
// Security & Memory Sanitization Note:
// Go strings are immutable and cannot be safely zeroed out in memory. For sensitive passwords,
// callers should prefer Hash([]byte) and Verify([]byte, []byte), wiping raw password buffers
// immediately with ZeroBytes() after invocation.
type Argon2idHasher struct {
	memory  uint32
	time    uint32
	threads uint8
	keyLen  uint32
	saltLen int
}

var _ Hasher = (*Argon2idHasher)(nil)

// NewArgon2idHasher creates an Argon2idHasher instance using parameters recommended by RFC 9106:
// 64 MiB memory (m=65536), 3 iterations (t=3), 4 threads (p=4), 32-byte key, 16-byte salt.
func NewArgon2idHasher() *Argon2idHasher {
	return &Argon2idHasher{
		memory:  DefaultArgon2Memory,
		time:    DefaultArgon2Time,
		threads: DefaultArgon2Threads,
		keyLen:  DefaultArgon2KeyLen,
		saltLen: DefaultArgon2SaltLen,
	}
}

// NewArgon2idHasherWithParams creates an Argon2idHasher with custom parameters, validating DoS boundaries.
func NewArgon2idHasherWithParams(memory, time uint32, threads uint8, keyLen uint32, saltLen int) (*Argon2idHasher, error) {
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return nil, errors.Errorf("argon2 memory %d KiB out of acceptable range [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return nil, errors.Errorf("argon2 iterations %d out of acceptable range [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return nil, errors.Errorf("argon2 threads %d out of acceptable range [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if keyLen < 16 || keyLen > MaxArgon2MaterialLen {
		return nil, errors.Errorf("argon2 key length %d out of acceptable range [16, %d]", keyLen, MaxArgon2MaterialLen)
	}
	if saltLen < 8 || saltLen > MaxArgon2MaterialLen {
		return nil, errors.Errorf("argon2 salt length %d out of acceptable range [8, %d]", saltLen, MaxArgon2MaterialLen)
	}

	return &Argon2idHasher{
		memory:  memory,
		time:    time,
		threads: threads,
		keyLen:  keyLen,
		saltLen: saltLen,
	}, nil
}

// Hash hashes the input byte slice using Argon2id and returns the PHC-formatted hash bytes.
func (h *Argon2idHasher) Hash(data []byte) ([]byte, error) {
	salt := make([]byte, h.saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, errors.WrapIf(err, "failed to generate random salt for argon2id")
	}

	hash := argon2.IDKey(data, salt, h.time, h.memory, h.threads, h.keyLen)

	saltB64 := base64.RawStdEncoding.EncodeToString(salt)
	hashB64 := base64.RawStdEncoding.EncodeToString(hash)

	phc := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.memory, h.time, h.threads, saltB64, hashB64)

	return []byte(phc), nil
}

// Verify checks whether data matches the PHC-formatted Argon2id hash bytes.
// It auto-parses parameters from the hash itself, allowing parameter upgrades over time.
func (h *Argon2idHasher) Verify(data, hash []byte) (bool, error) {
	return h.VerifyString(string(data), string(hash))
}

// HashString hashes a password string using Argon2id and returns a self-describing PHC string.
func (h *Argon2idHasher) HashString(password string) (string, error) {
	phc, err := h.Hash([]byte(password))
	if err != nil {
		return "", err
	}
	return string(phc), nil
}

// VerifyString checks whether a password matches the formatted Argon2id hash string.
func (h *Argon2idHasher) VerifyString(password, hashStr string) (bool, error) {
	hashStr = strings.TrimSpace(hashStr)

	if !strings.HasPrefix(hashStr, "$argon2id$") {
		return false, errors.New("invalid argon2id PHC format: missing $argon2id$ prefix")
	}

	parts := strings.Split(hashStr, "$")
	// Standard parts:
	// With v:    ["", "argon2id", "v=19", "m=65536,t=3,p=4", "<salt>", "<hash>"] -> len = 6
	// Without v: ["", "argon2id", "m=65536,t=3,p=4", "<salt>", "<hash>"]         -> len = 5

	var paramPart, saltPart, hashPart string
	var version uint32 = argon2.Version

	switch len(parts) {
	case 6:
		if strings.HasPrefix(parts[2], "v=") {
			vVal, err := strconv.ParseUint(strings.TrimPrefix(parts[2], "v="), 10, 32)
			if err != nil {
				return false, errors.WrapIf(err, "invalid argon2 version parameter")
			}
			version = uint32(vVal)
		}
		paramPart = parts[3]
		saltPart = parts[4]
		hashPart = parts[5]
	case 5:
		paramPart = parts[2]
		saltPart = parts[3]
		hashPart = parts[4]
	default:
		return false, errors.New("invalid argon2id PHC segment count")
	}

	if version != argon2.Version {
		return false, errors.Errorf("unsupported argon2 version: %d (expected %d)", version, argon2.Version)
	}

	// Parse parameters: m=...,t=...,p=...
	params := strings.Split(paramPart, ",")
	var memory, time uint32
	var threads uint8

	for _, param := range params {
		kv := strings.SplitN(param, "=", 2)
		if len(kv) != 2 {
			return false, errors.Errorf("malformed argon2 parameter: %s", param)
		}
		val, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false, errors.WrapIf(err, "invalid parameter integer value")
		}
		switch kv[0] {
		case "m":
			memory = uint32(val)
		case "t":
			time = uint32(val)
		case "p":
			if val > math.MaxUint8 {
				return false, errors.Errorf("threads value %d overflow uint8", val)
			}
			threads = uint8(val)

		}
	}

	// Enforce DoS bounds
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return false, errors.Errorf("argon2 memory %d KiB out of acceptable safety bounds [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return false, errors.Errorf("argon2 iterations %d out of acceptable safety bounds [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return false, errors.Errorf("argon2 threads %d out of acceptable safety bounds [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}

	// Decode Salt
	salt, err := base64.RawStdEncoding.DecodeString(saltPart)
	if err != nil {
		salt, err = base64.StdEncoding.DecodeString(saltPart)
		if err != nil {
			return false, errors.WrapIf(err, "failed to decode argon2 salt")
		}
	}

	// Decode Hash
	expectedHash, err := base64.RawStdEncoding.DecodeString(hashPart)
	if err != nil {
		expectedHash, err = base64.StdEncoding.DecodeString(hashPart)
		if err != nil {
			return false, errors.WrapIf(err, "failed to decode argon2 expected hash")
		}
	}

	if len(salt) == 0 || len(salt) > MaxArgon2MaterialLen || len(expectedHash) == 0 || len(expectedHash) > MaxArgon2MaterialLen {
		return false, errors.New("argon2 salt or hash length is invalid or exceeds safety limits")
	}

	l := len(expectedHash)
	if uint64(l) > math.MaxUint32 {
		return false, errors.New("expectedHash too long")
	}
	derived := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(l))

	return subtle.ConstantTimeCompare(derived, expectedHash) == 1, nil
}
