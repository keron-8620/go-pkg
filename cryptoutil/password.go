package cryptoutil

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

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

	// minPHCHashLength 是验证外部 PHC 哈希时允许的最短摘要长度。验证按
	// 哈希自报的长度派生密钥；若接受 1 字节摘要，错误口令只需约 256 次
	// 猜测就能碰撞成功，等同于绕过认证。生成端始终 >= 8 字节盐和默认
	// 摘要长度（32 字节），16 字节下限不影响与常见实现的互操作。
	minPHCHashLength = 16
)

// GeneratePassword returns a cryptographically random password that satisfies
// the strictest built-in password policy (level 3): it always contains at
// least one lowercase letter, one uppercase letter, one digit and one symbol.
// It is used by the admin bootstrap command so operators never have to invent
// (or reuse) an initial credential.
func GeneratePassword(length int) (string, error) {
	if length < minGeneratedPassword {
		return "", sentinelf(ErrInvalidParameter, "generated password length must be at least %d, got %d", minGeneratedPassword, length)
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
		return 0, sentinelf(ErrInvalidParameter, "empty alphabet")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
	if err != nil {
		return 0, wrapIf(err, "generate random character")
	}
	return alphabet[n.Int64()], nil
}

func shuffleBytes(buf []byte) error {
	for i := len(buf) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return wrapIf(err, "shuffle password")
		}
		j := int(n.Int64())
		buf[i], buf[j] = buf[j], buf[i]
	}
	return nil
}

// MaxBcryptCost is the default highest bcrypt cost accepted for hashing and verification.
// It can be raised for verification only with NewBcryptHasherWithMaxCost (migration path).
//
// bcrypt itself permits costs up to 31, and every increment doubles the number of
// Blowfish key-expansion rounds. Accepting an attacker-supplied cost-31 hash would
// therefore keep a verifier busy for roughly 2^31 rounds (hours of CPU), turning a
// stored hash into a denial-of-service vector. Capping at 14 bounds a single
// verification to well under a second on typical hardware while remaining above
// bcrypt.DefaultCost (10). Raise this deliberately only when a legacy store really
// requires higher cost values.
const MaxBcryptCost = 14

// MaxBcryptPasswordLength is bcrypt's fixed input limit: the algorithm only consumes the
// first 72 bytes of a password, so longer inputs would be silently truncated and two
// different passwords sharing a 72-byte prefix would verify interchangeably. Hash rejects
// longer input with ErrInvalidParameter instead of truncating; Verify does the same, so a
// caller never gets a misleading match for a truncated credential.
const MaxBcryptPasswordLength = 72

// BcryptHasher implements password hashing using bcrypt.
//
// Cost policy: hashes are generated with costs in [bcrypt.MinCost, MaxBcryptCost]
// and verification rejects hashes outside that window before running the key
// expansion, so a malicious hash cannot pin a CPU core for hours. Applications that
// must verify a legacy store with higher costs can raise the verification ceiling
// with NewBcryptHasherWithMaxCost and re-hash on successful login.
//
// Memory Sanitization Note:
// Go strings are immutable and cannot be safely wiped from memory. For sensitive credentials,
// prefer using Hash([]byte) and Verify([]byte, []byte), wiping the password byte slice with
// ZeroBytes() immediately after use. Verify never converts the password to a string.
type BcryptHasher struct {
	cost    int
	maxCost int

	// legacyTruncate enables the historical bcrypt behavior of truncating input at
	// MaxBcryptPasswordLength bytes. It exists only for verifying legacy stores
	// that already contain hashes of truncated passwords; never use it for new
	// passwords. See NewBcryptHasherWithLegacyTruncation.
	legacyTruncate bool
}

// NewBcryptHasher creates a BcryptHasher instance with the specified cost (0 selects
// bcrypt.DefaultCost). The cost is validated immediately against
// [bcrypt.MinCost, MaxBcryptCost]; out-of-range values return ErrInvalidParameter
// instead of producing a hasher that fails on first use.
func NewBcryptHasher(cost int) (*BcryptHasher, error) {
	return NewBcryptHasherWithMaxCost(cost, MaxBcryptCost)
}

// NewBcryptHasherWithLegacyTruncation creates a BcryptHasher that truncates input
// longer than MaxBcryptPasswordLength bytes, matching bcrypt's historical silent
// truncation. Use it only to keep verifying a legacy password store whose hashes
// were produced from truncated passwords (re-hash on successful login with
// NewBcryptHasher and migrate users to full-length passwords). New passwords must
// use NewBcryptHasher, which rejects over-length input with ErrInvalidParameter.
//
// cost defaults to bcrypt.DefaultCost when 0 and must be within
// [bcrypt.MinCost, MaxBcryptCost]; verification accepts hashes up to MaxBcryptCost.
// Out-of-range costs return ErrInvalidParameter.
func NewBcryptHasherWithLegacyTruncation(cost int) (*BcryptHasher, error) {
	hasher, err := NewBcryptHasher(cost)
	if err != nil {
		return nil, err
	}
	hasher.legacyTruncate = true
	return hasher, nil
}

// NewBcryptHasherWithMaxCost creates a BcryptHasher that hashes with cost and accepts
// verification of existing hashes up to maxCost. Use this only to migrate a legacy
// password store whose hashes were generated with a cost above MaxBcryptCost: every
// verification at such a cost performs 2^cost key-expansion rounds, so keep the window
// as small as the store allows and re-hash on successful login.
// cost and maxCost must be within [bcrypt.MinCost, bcrypt.MaxCost]; cost must not
// exceed maxCost; a zero cost selects bcrypt.DefaultCost and a zero maxCost selects
// MaxBcryptCost.
func NewBcryptHasherWithMaxCost(cost, maxCost int) (*BcryptHasher, error) {
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}
	if maxCost == 0 {
		maxCost = MaxBcryptCost
	}
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return nil, sentinelf(ErrInvalidParameter, "invalid bcrypt cost %d: must be within [%d, %d]", cost, bcrypt.MinCost, bcrypt.MaxCost)
	}
	if maxCost < bcrypt.MinCost || maxCost > bcrypt.MaxCost {
		return nil, sentinelf(ErrInvalidParameter, "invalid bcrypt maximum cost %d: must be within [%d, %d]", maxCost, bcrypt.MinCost, bcrypt.MaxCost)
	}
	if cost > maxCost {
		return nil, sentinelf(ErrInvalidParameter, "bcrypt cost %d exceeds maximum accepted cost %d", cost, maxCost)
	}
	return &BcryptHasher{cost: cost, maxCost: maxCost}, nil
}

// preparePassword applies the bcrypt length policy: reject over-length input by
// default, or truncate it when the hasher was created for legacy compatibility.
func (h *BcryptHasher) preparePassword(data []byte) ([]byte, error) {
	if len(data) <= MaxBcryptPasswordLength {
		return data, nil
	}
	if h.legacyTruncate {
		return data[:MaxBcryptPasswordLength], nil
	}
	return nil, sentinelf(ErrInvalidParameter, "password length %d exceeds bcrypt limit of %d bytes", len(data), MaxBcryptPasswordLength)
}

// Hash hashes the input byte slice using bcrypt.
// Input longer than MaxBcryptPasswordLength bytes is rejected with ErrInvalidParameter
// rather than silently truncated. A hasher created by
// NewBcryptHasherWithLegacyTruncation truncates at the limit instead.
func (h *BcryptHasher) Hash(data []byte) ([]byte, error) {
	if h == nil {
		return nil, sentinelf(ErrInvalidParameter, "nil BcryptHasher")
	}
	data, err := h.preparePassword(data)
	if err != nil {
		return nil, err
	}
	limit := h.maxCost
	if limit == 0 {
		limit = MaxBcryptCost
	}
	if h.cost < bcrypt.MinCost || h.cost > limit {
		return nil, sentinelf(ErrInvalidParameter, "invalid bcrypt cost %d: must be within [%d, %d]", h.cost, bcrypt.MinCost, limit)
	}
	hashed, err := bcrypt.GenerateFromPassword(data, h.cost)
	if err != nil {
		return nil, wrapIf(err, "failed to generate bcrypt hash")
	}
	return hashed, nil
}

// Verify checks whether data matches the bcrypt hash.
// The cost encoded in the hash is validated against MaxBcryptCost before any key
// expansion is performed; an over-priced hash is rejected with ErrInvalidParameter.
// Passwords longer than MaxBcryptPasswordLength are rejected rather than truncated,
// except on a hasher created by NewBcryptHasherWithLegacyTruncation, which truncates
// to keep verifying legacy hashes.
func (h *BcryptHasher) Verify(data, hash []byte) (bool, error) {
	if h == nil {
		return false, sentinelf(ErrInvalidParameter, "nil BcryptHasher")
	}
	data, err := h.preparePassword(data)
	if err != nil {
		return false, err
	}
	cost, err := bcrypt.Cost(hash)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid bcrypt hash format")
	}
	limit := h.maxCost
	if limit == 0 {
		limit = MaxBcryptCost
	}
	if cost > limit {
		return false, sentinelf(ErrInvalidParameter, "bcrypt cost %d exceeds maximum allowed %d", cost, limit)
	}
	err = bcrypt.CompareHashAndPassword(hash, data)
	if err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return false, nil
		}
		return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid bcrypt hash format")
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

// HashIsFormatted reports that Hash returns a self-describing bcrypt string.
func (h *BcryptHasher) HashIsFormatted() bool { return true }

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
//
// Verification also accepts the legacy non-PHC form base64(salt || digest) for externally
// produced stores. Both forms require a digest of at least minPHCHashLength bytes: the
// digest length comes from the stored hash, so a shorter one would let an attacker-supplied
// hash authenticate wrong passwords.
//
// The legacy form does not encode a salt length, so verification splits the payload at the
// hasher's configured saltLen (16 by default). Hashes written with a different salt length
// never verify; re-hash them as PHC strings or construct the hasher with the matching
// NewScryptHasherWithParams saltLen.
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
// Parameters are validated against the same safety bounds used during hashing
// and verification, so invalid values are rejected up front instead of failing
// (or panicking) at use time.
func NewScryptHasherWithParams(saltLen, n, r, p, keyLen int) (*ScryptHasher, error) {
	if err := validateScryptParams(saltLen, n, r, p, keyLen); err != nil {
		return nil, err
	}
	return &ScryptHasher{
		saltLen: saltLen,
		n:       n,
		r:       r,
		p:       p,
		keyLen:  keyLen,
	}, nil
}

// validateScryptParams checks scrypt parameters against the same safe bounds used
// for hashing and verification, preventing accidental over-allocation or hangs.
func validateScryptParams(saltLen, n, r, p, keyLen int) error {
	if saltLen < 8 || saltLen > MaxScryptMaterialLen {
		return sentinelf(ErrInvalidParameter, "scrypt salt length %d out of acceptable range [8, %d]", saltLen, MaxScryptMaterialLen)
	}
	if n < 2 || n > MaxScryptCostN || n&(n-1) != 0 {
		return sentinelf(ErrInvalidParameter, "scrypt N %d must be a power of two within [2, %d]", n, MaxScryptCostN)
	}
	if r < 1 || r > MaxScryptR {
		return sentinelf(ErrInvalidParameter, "scrypt r %d out of acceptable range [1, %d]", r, MaxScryptR)
	}
	if p < 1 || p > MaxScryptP {
		return sentinelf(ErrInvalidParameter, "scrypt p %d out of acceptable range [1, %d]", p, MaxScryptP)
	}
	if keyLen < 16 || keyLen > MaxScryptMaterialLen {
		return sentinelf(ErrInvalidParameter, "scrypt key length %d out of acceptable range [16, %d]", keyLen, MaxScryptMaterialLen)
	}
	if int64(128)*int64(n)*int64(r) > MaxScryptMemoryLimit {
		return sentinelf(ErrInvalidParameter, "scrypt parameters exceed memory limit (128*N*r > %d bytes)", MaxScryptMemoryLimit)
	}
	return nil
}

// validateParams checks hasher parameters against the same safe bounds used for verification,
// preventing accidental over-allocation or hangs during hashing.
func (h *ScryptHasher) validateParams() error {
	if h == nil {
		return sentinelf(ErrInvalidParameter, "nil ScryptHasher")
	}
	return validateScryptParams(h.saltLen, h.n, h.r, h.p, h.keyLen)
}

// Hash hashes the input byte slice using scrypt and returns the PHC-formatted hash bytes.
// Callers can pass byte slices directly and sanitize them with ZeroBytes() immediately after use.
func (h *ScryptHasher) Hash(data []byte) ([]byte, error) {
	if err := h.validateParams(); err != nil {
		return nil, err
	}
	salt := make([]byte, h.saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, wrapIf(err, "failed to generate salt")
	}

	hash, err := scrypt.Key(data, salt, h.n, h.r, h.p, h.keyLen)
	if err != nil {
		return nil, wrapIf(err, "failed to derive scrypt key")
	}

	ln := int(math.Round(math.Log2(float64(h.n))))
	saltB64 := base64.RawStdEncoding.EncodeToString(salt)
	hashB64 := base64.RawStdEncoding.EncodeToString(hash)

	phc := fmt.Sprintf("$scrypt$ln=%d,r=%d,p=%d$%s$%s", ln, h.r, h.p, saltB64, hashB64)
	return []byte(phc), nil
}

// Verify verifies whether byte-slice data matches the PHC-formatted hash bytes.
// The password is passed to scrypt.Key as a []byte (never copied into an immutable
// string), so callers can sanitize their buffer with ZeroBytes() afterwards.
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
// The password bytes are not converted into an immutable string.
func (h *ScryptHasher) VerifyBytes(data, hashBytes []byte) (bool, error) {
	return h.verifyBytes(data, string(hashBytes))
}

// HashIsFormatted reports that Hash returns a self-describing PHC scrypt string.
func (h *ScryptHasher) HashIsFormatted() bool { return true }

// VerifyString checks whether a password matches the formatted scrypt hash.
// It parses n, r, p, and salt from the hash itself, allowing parameter upgrades over time.
func (h *ScryptHasher) VerifyString(password, hashStr string) (bool, error) {
	return h.verifyBytes([]byte(password), hashStr)
}

// verifyBytes implements scrypt verification over password bytes. hashStr is public
// material (a PHC string or a legacy base64 blob); the password remains a []byte all
// the way to scrypt.Key so callers keep control over wiping it.
func (h *ScryptHasher) verifyBytes(data []byte, hashStr string) (bool, error) {
	hashStr = strings.TrimSpace(hashStr)

	// Check for standard PHC format: $scrypt$ln=<ln>,r=<r>,p=<p>$<salt>$<hash>
	if strings.HasPrefix(hashStr, "$scrypt$") {
		parts := strings.Split(hashStr, "$")
		// parts: ["", "scrypt", "ln=..,r=..,p=..", "<salt>", "<hash>"]
		if len(parts) != 5 {
			return false, sentinelf(ErrInvalidHashFormat, "invalid scrypt PHC format")
		}

		params := strings.Split(parts[2], ",")
		var n, r, p int
		var seenLn, seenN, seenR, seenP bool
		for _, param := range params {
			kv := strings.SplitN(param, "=", 2)
			if len(kv) != 2 || kv[0] == "" {
				return false, sentinelf(ErrInvalidHashFormat, "malformed scrypt parameter: %s", param)
			}
			val, err := strconv.Atoi(kv[1])
			if err != nil {
				return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid parameter integer value")
			}
			switch kv[0] {
			case "ln":
				if seenLn || seenN {
					return false, sentinelf(ErrInvalidHashFormat, "duplicate scrypt cost parameter")
				}
				seenLn = true
				if val < 1 || val > 20 {
					return false, sentinelf(ErrInvalidHashFormat, "scrypt ln must be between 1 and 20")
				}
				n = 1 << uint(val)
			case "n":
				if seenLn || seenN {
					return false, sentinelf(ErrInvalidHashFormat, "duplicate scrypt cost parameter")
				}
				seenN = true
				n = val
			case "r":
				if seenR {
					return false, sentinelf(ErrInvalidHashFormat, "duplicate scrypt r parameter")
				}
				seenR = true
				r = val
			case "p":
				if seenP {
					return false, sentinelf(ErrInvalidHashFormat, "duplicate scrypt p parameter")
				}
				seenP = true
				p = val
			default:
				return false, sentinelf(ErrInvalidHashFormat, "unknown scrypt parameter: %s", kv[0])
			}
		}
		if !seenLn && !seenN {
			return false, sentinelf(ErrInvalidHashFormat, "scrypt PHC hash is missing the ln/n cost parameter")
		}
		if !seenR || !seenP {
			return false, sentinelf(ErrInvalidHashFormat, "scrypt PHC hash is missing the r or p parameter")
		}

		if n <= 1 || (n&(n-1)) != 0 || n > MaxScryptCostN || r <= 0 || r > MaxScryptR || p <= 0 || p > MaxScryptP {
			return false, sentinelf(ErrInvalidParameter, "scrypt parameters exceed acceptable safety limits or are invalid")
		}

		mem := int64(128) * int64(n) * int64(r)
		if mem > MaxScryptMemoryLimit {
			return false, sentinelf(ErrInvalidParameter, "scrypt memory requirement (%d bytes) exceeds safety limit (%d bytes)", mem, MaxScryptMemoryLimit)
		}

		salt, err := base64.RawStdEncoding.DecodeString(parts[3])
		if err != nil {
			// Fallback to standard base64 if padded
			salt, err = base64.StdEncoding.DecodeString(parts[3])
			if err != nil {
				return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode scrypt salt")
			}
		}

		expectedHash, err := base64.RawStdEncoding.DecodeString(parts[4])
		if err != nil {
			expectedHash, err = base64.StdEncoding.DecodeString(parts[4])
			if err != nil {
				return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode scrypt hash")
			}
		}

		// Verification intentionally accepts salts as short as one byte for
		// interoperability with externally produced PHC hashes; generation always uses
		// at least 8 bytes.
		if len(salt) == 0 || len(salt) > MaxScryptMaterialLen || len(expectedHash) < minPHCHashLength || len(expectedHash) > MaxScryptMaterialLen {
			return false, sentinelf(ErrInvalidHashFormat, "scrypt salt or hash length is invalid or exceeds safety limits")
		}

		derived, err := scrypt.Key(data, salt, n, r, p, len(expectedHash))
		if err != nil {
			return false, wrapIf(err, "failed to derive scrypt key during verification")
		}

		return subtle.ConstantTimeCompare(derived, expectedHash) == 1, nil
	}

	// Legacy format fallback: base64(salt || hash). The hasher's own parameters
	// are used here, so validate them first: an unchecked hasher would otherwise
	// slice with a negative saltLen and panic.
	if err := h.validateParams(); err != nil {
		return false, err
	}
	hashBytes, err := base64.StdEncoding.DecodeString(hashStr)
	if err != nil {
		return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode hash")
	}

	// The digest must be at least minPHCHashLength bytes, exactly like the PHC path
	// above: scrypt.Key is asked for len(expectedHash) bytes, so a 1-byte digest
	// makes a wrong password match with ~1/256 probability per attempt. Rejecting
	// short digests keeps the legacy format from reintroducing that bypass.
	if len(hashBytes) <= h.saltLen || len(hashBytes)-h.saltLen < minPHCHashLength ||
		len(hashBytes) > MaxScryptMaterialLen*2 {
		return false, sentinelf(ErrInvalidHashFormat, "invalid hash length for legacy format")
	}

	salt := hashBytes[:h.saltLen]
	expectedHash := hashBytes[h.saltLen:]

	computed, err := scrypt.Key(data, salt, h.n, h.r, h.p, len(expectedHash))
	if err != nil {
		return false, wrapIf(err, "failed to derive scrypt key")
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
		return nil, sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable range [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return nil, sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable range [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return nil, sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable range [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if keyLen < 16 || keyLen > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "argon2 key length %d out of acceptable range [16, %d]", keyLen, MaxArgon2MaterialLen)
	}
	if saltLen < 8 || saltLen > MaxArgon2MaterialLen {
		return nil, sentinelf(ErrInvalidParameter, "argon2 salt length %d out of acceptable range [8, %d]", saltLen, MaxArgon2MaterialLen)
	}

	return &Argon2idHasher{
		memory:  memory,
		time:    time,
		threads: threads,
		keyLen:  keyLen,
		saltLen: saltLen,
	}, nil
}

// validateParams checks hasher parameters against the same safe bounds used by
// NewArgon2idHasherWithParams and verification. This makes a zero-value or hand-built
// hasher fail with an error instead of panicking inside argon2.IDKey.
func (h *Argon2idHasher) validateParams() error {
	if h == nil {
		return sentinelf(ErrInvalidParameter, "nil Argon2idHasher")
	}
	if h.memory < MinArgon2Memory || h.memory > MaxArgon2Memory {
		return sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable range [%d, %d]", h.memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if h.time < MinArgon2Time || h.time > MaxArgon2Time {
		return sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable range [%d, %d]", h.time, MinArgon2Time, MaxArgon2Time)
	}
	if h.threads < MinArgon2Threads || h.threads > MaxArgon2Threads {
		return sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable range [%d, %d]", h.threads, MinArgon2Threads, MaxArgon2Threads)
	}
	if h.keyLen < 16 || h.keyLen > MaxArgon2MaterialLen {
		return sentinelf(ErrInvalidParameter, "argon2 key length %d out of acceptable range [16, %d]", h.keyLen, MaxArgon2MaterialLen)
	}
	if h.saltLen < 8 || h.saltLen > MaxArgon2MaterialLen {
		return sentinelf(ErrInvalidParameter, "argon2 salt length %d out of acceptable range [8, %d]", h.saltLen, MaxArgon2MaterialLen)
	}
	return nil
}

// Hash hashes the input byte slice using Argon2id and returns the PHC-formatted hash bytes.
func (h *Argon2idHasher) Hash(data []byte) ([]byte, error) {
	if err := h.validateParams(); err != nil {
		return nil, err
	}
	salt := make([]byte, h.saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, wrapIf(err, "failed to generate random salt for argon2id")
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
// The password remains a []byte all the way to argon2.IDKey; only the public hash
// material is converted to a string for parsing.
func (h *Argon2idHasher) Verify(data, hash []byte) (bool, error) {
	return h.verify(data, string(hash))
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
	return h.verify([]byte(password), hashStr)
}

// verify implements Argon2id verification over password bytes; hashStr is the public
// PHC string parsed for parameters, salt, and the expected tag.
func (h *Argon2idHasher) verify(data []byte, hashStr string) (bool, error) {
	hashStr = strings.TrimSpace(hashStr)

	if !strings.HasPrefix(hashStr, "$argon2id$") {
		return false, sentinelf(ErrInvalidHashFormat, "invalid argon2id PHC format: missing $argon2id$ prefix")
	}

	parts := strings.Split(hashStr, "$")
	// Standard parts:
	// With v:    ["", "argon2id", "v=19", "m=65536,t=3,p=4", "<salt>", "<hash>"] -> len = 6
	// Without v: ["", "argon2id", "m=65536,t=3,p=4", "<salt>", "<hash>"]         -> len = 5

	var paramPart, saltPart, hashPart string
	var version uint32 = argon2.Version

	switch len(parts) {
	case 6:
		if !strings.HasPrefix(parts[2], "v=") {
			return false, sentinelf(ErrInvalidHashFormat, "invalid argon2 PHC version segment: %s", parts[2])
		}
		vVal, err := strconv.ParseUint(strings.TrimPrefix(parts[2], "v="), 10, 32)
		if err != nil {
			return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid argon2 version parameter")
		}
		version = uint32(vVal)
		paramPart = parts[3]
		saltPart = parts[4]
		hashPart = parts[5]
	case 5:
		paramPart = parts[2]
		saltPart = parts[3]
		hashPart = parts[4]
	default:
		return false, sentinelf(ErrInvalidHashFormat, "invalid argon2id PHC segment count")
	}

	if version != argon2.Version {
		return false, sentinelf(ErrUnsupportedFormat, "unsupported argon2 version: %d (expected %d)", version, argon2.Version)
	}

	// Parse parameters: m=...,t=...,p=...
	params := strings.Split(paramPart, ",")
	var memory, time uint32
	var threads uint8
	var seenM, seenT, seenP bool

	for _, param := range params {
		kv := strings.SplitN(param, "=", 2)
		if len(kv) != 2 || kv[0] == "" {
			return false, sentinelf(ErrInvalidHashFormat, "malformed argon2 parameter: %s", param)
		}
		val, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false, wrapSentinel(err, ErrInvalidHashFormat, "invalid parameter integer value")
		}
		switch kv[0] {
		case "m":
			if seenM {
				return false, sentinelf(ErrInvalidHashFormat, "duplicate argon2 memory parameter")
			}
			seenM = true
			memory = uint32(val)
		case "t":
			if seenT {
				return false, sentinelf(ErrInvalidHashFormat, "duplicate argon2 time parameter")
			}
			seenT = true
			time = uint32(val)
		case "p":
			if seenP {
				return false, sentinelf(ErrInvalidHashFormat, "duplicate argon2 threads parameter")
			}
			seenP = true
			if val > math.MaxUint8 {
				return false, sentinelf(ErrInvalidHashFormat, "threads value %d overflow uint8", val)
			}
			threads = uint8(val)
		default:
			return false, sentinelf(ErrInvalidHashFormat, "unknown argon2 parameter: %s", kv[0])
		}
	}
	if !seenM || !seenT || !seenP {
		return false, sentinelf(ErrInvalidHashFormat, "argon2 PHC hash is missing one of m, t, p")
	}

	// Enforce DoS bounds
	if memory < MinArgon2Memory || memory > MaxArgon2Memory {
		return false, sentinelf(ErrInvalidParameter, "argon2 memory %d KiB out of acceptable safety bounds [%d, %d]", memory, MinArgon2Memory, MaxArgon2Memory)
	}
	if time < MinArgon2Time || time > MaxArgon2Time {
		return false, sentinelf(ErrInvalidParameter, "argon2 iterations %d out of acceptable safety bounds [%d, %d]", time, MinArgon2Time, MaxArgon2Time)
	}
	if threads < MinArgon2Threads || threads > MaxArgon2Threads {
		return false, sentinelf(ErrInvalidParameter, "argon2 threads %d out of acceptable safety bounds [%d, %d]", threads, MinArgon2Threads, MaxArgon2Threads)
	}

	// Decode Salt
	salt, err := base64.RawStdEncoding.DecodeString(saltPart)
	if err != nil {
		salt, err = base64.StdEncoding.DecodeString(saltPart)
		if err != nil {
			return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode argon2 salt")
		}
	}

	// Decode Hash
	expectedHash, err := base64.RawStdEncoding.DecodeString(hashPart)
	if err != nil {
		expectedHash, err = base64.StdEncoding.DecodeString(hashPart)
		if err != nil {
			return false, wrapSentinel(err, ErrInvalidHashFormat, "failed to decode argon2 expected hash")
		}
	}

	if len(salt) == 0 || len(salt) > MaxArgon2MaterialLen || len(expectedHash) < minPHCHashLength || len(expectedHash) > MaxArgon2MaterialLen {
		// Verification intentionally accepts salts as short as one byte for
		// interoperability with externally produced PHC hashes; generation always uses
		// at least 8 bytes. The digest itself must be at least minPHCHashLength:
		// deriving to a attacker-chosen tiny length would make offline guessing trivial.
		return false, sentinelf(ErrInvalidHashFormat, "argon2 salt or hash length is invalid or exceeds safety limits")
	}

	l := len(expectedHash)
	// #nosec G115 -- l <= MaxArgon2MaterialLen (1024) is enforced above.
	derived := argon2.IDKey(data, salt, time, memory, threads, uint32(l))

	return subtle.ConstantTimeCompare(derived, expectedHash) == 1, nil
}

// HashIsFormatted reports that Hash returns a self-describing PHC Argon2id string.
func (h *Argon2idHasher) HashIsFormatted() bool { return true }
