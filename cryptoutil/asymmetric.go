package cryptoutil

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"strings"
)

// MinRSABits is the minimum recommended RSA key length (2048 bits for NIST SP 800-57 compliance).
const MinRSABits = 2048

// MaxRSABits is the upper bound accepted by GenerateRSAKeyPair and enforced by
// ValidateRSAKeySize (16384 bits). Larger requests are almost always a
// configuration error and can consume excessive CPU and memory.
const MaxRSABits = 16384

// GenerateRSAKeyPair generates an RSA private and public key pair of the specified bit length.
// If bits <= 0, it defaults to 2048 bits. Keys below MinRSABits are rejected; keys above
// MaxRSABits are rejected to avoid accidental resource exhaustion.
func GenerateRSAKeyPair(bits int) (*rsa.PrivateKey, *rsa.PublicKey, error) {
	if bits <= 0 {
		bits = MinRSABits
	}
	if bits < MinRSABits {
		return nil, nil, sentinelf(ErrInvalidKeySize, "RSA key size %d bits is too weak: minimum is %d bits", bits, MinRSABits)
	}
	if bits > MaxRSABits {
		return nil, nil, sentinelf(ErrInvalidParameter, "RSA key size %d bits is too large: maximum is %d bits", bits, MaxRSABits)
	}

	priv, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return nil, nil, wrapIf(err, "failed to generate RSA key pair")
	}
	return priv, &priv.PublicKey, nil
}

// GenerateECDSAKeyPair generates an ECDSA key pair using the specified elliptic curve.
// If curve is nil, elliptic.P256() is used by default. Only the standard-library
// P-256, P-384, and P-521 curve instances are accepted (matched by identity); P-224,
// custom curves, and wrappers that merely report a standard Params().Name are rejected,
// consistent with the curve policy enforced by Sign and VerifySignature.
func GenerateECDSAKeyPair(curve elliptic.Curve) (*ecdsa.PrivateKey, *ecdsa.PublicKey, error) {
	if curve == nil {
		curve = elliptic.P256()
	}

	if !isSupportedECDSACurve(curve) {
		name := "<nil>"
		if params := curve.Params(); params != nil {
			name = params.Name
		}
		return nil, nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported ECDSA curve %q: use the standard-library P-256, P-384, or P-521 instances", name)
	}

	priv, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		return nil, nil, wrapIf(err, "failed to generate ECDSA key pair")
	}
	return priv, &priv.PublicKey, nil
}

// GenerateEd25519KeyPair generates an Ed25519 key pair for high-performance Edwards-curve digital signatures.
func GenerateEd25519KeyPair() (ed25519.PrivateKey, ed25519.PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, wrapIf(err, "failed to generate Ed25519 key pair")
	}
	return priv, pub, nil
}

// ExtractPublicKey extracts the public key from a supported private key (RSA, ECDSA, or Ed25519).
// Standard-library private keys (and any crypto.Signer) are handled through the Signer interface;
// types that do not implement crypto.Signer are rejected.
func ExtractPublicKey(key crypto.PrivateKey) (crypto.PublicKey, error) {
	if key == nil {
		return nil, sentinelf(ErrInvalidParameter, "private key cannot be nil")
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported private key type for public key extraction: %T", key)
	}
	return signer.Public(), nil
}

// EncodePEM wraps DER-encoded bytes in a standard PEM block.
func EncodePEM(blockType string, derBytes []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{
		Type:  blockType,
		Bytes: derBytes,
	})
}

// DecodePEM decodes the first PEM block from pemBytes.
func DecodePEM(pemBytes []byte) (*pem.Block, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, sentinelf(ErrInvalidParameter, "data is not valid PEM format")
	}
	return block, nil
}

// MarshalPrivateKeyPKCS8PEM serializes an RSA, ECDSA, or Ed25519 private key into standard PKCS#8 PEM format ("PRIVATE KEY").
func MarshalPrivateKeyPKCS8PEM(key crypto.PrivateKey) ([]byte, error) {
	if key == nil {
		return nil, sentinelf(ErrInvalidParameter, "private key cannot be nil")
	}

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, wrapIf(err, "failed to marshal private key to PKCS#8 DER")
	}
	// EncodePEM copies the DER into a new PEM buffer; wipe the temporary DER afterward.
	defer ZeroBytes(der)
	return EncodePEM("PRIVATE KEY", der), nil
}

// ParsePrivateKeyPEM parses a PEM-encoded private key.
// It supports PKCS#8 ("PRIVATE KEY"), PKCS#1 ("RSA PRIVATE KEY"), and SEC1 ("EC PRIVATE KEY").
// Legacy password-protected PEM (RFC 1423 "Proc-Type: 4,ENCRYPTED" / "DEK-Info") and PKCS#8
// encrypted keys ("ENCRYPTED PRIVATE KEY") are rejected with ErrUnsupportedAlgorithm; decrypt
// them before loading. This function never prompts for or accepts a passphrase.
func ParsePrivateKeyPEM(pemBytes []byte) (crypto.PrivateKey, error) {
	block, err := DecodePEM(pemBytes)
	if err != nil {
		return nil, err
	}

	encryptedPEM := false
	for name, value := range block.Headers {
		if strings.EqualFold(name, "DEK-Info") && value != "" {
			encryptedPEM = true
			break
		}
		if strings.EqualFold(name, "Proc-Type") && strings.Contains(strings.ToUpper(value), "ENCRYPTED") {
			encryptedPEM = true
			break
		}
	}
	if encryptedPEM {
		return nil, sentinelf(ErrUnsupportedAlgorithm, "encrypted PEM private keys are not supported: decrypt the key before loading")
	}

	switch block.Type {
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, wrapIf(err, "failed to parse PKCS#8 private key")
		}
		return key, nil
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, wrapIf(err, "failed to parse PKCS#1 RSA private key")
		}
		return key, nil
	case "EC PRIVATE KEY":
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, wrapIf(err, "failed to parse SEC1 EC private key")
		}
		return key, nil
	case "ENCRYPTED PRIVATE KEY":
		return nil, sentinelf(ErrUnsupportedAlgorithm, "encrypted PEM private keys are not supported: decrypt the key before loading")
	default:
		// Attempt fallback parsing for keys whose PEM type label is non-standard or missing.
		if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			return key, nil
		}
		if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			return key, nil
		}
		if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return key, nil
		}
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported private key PEM type %q: expected PRIVATE KEY, RSA PRIVATE KEY, or EC PRIVATE KEY", block.Type)
	}
}

// MarshalPublicKeyPKIXPEM serializes a public key into standard PKIX PEM format ("PUBLIC KEY").
func MarshalPublicKeyPKIXPEM(pub crypto.PublicKey) ([]byte, error) {
	if pub == nil {
		return nil, sentinelf(ErrInvalidParameter, "public key cannot be nil")
	}

	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, wrapIf(err, "failed to marshal public key to PKIX DER")
	}
	return EncodePEM("PUBLIC KEY", der), nil
}

// ParsePublicKeyPEM parses a PEM-encoded public key.
// It supports standard PKIX ("PUBLIC KEY") and PKCS#1 ("RSA PUBLIC KEY").
func ParsePublicKeyPEM(pemBytes []byte) (crypto.PublicKey, error) {
	block, err := DecodePEM(pemBytes)
	if err != nil {
		return nil, err
	}

	switch block.Type {
	case "PUBLIC KEY":
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, wrapIf(err, "failed to parse PKIX public key")
		}
		return pub, nil
	case "RSA PUBLIC KEY":
		pub, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, wrapIf(err, "failed to parse PKCS#1 RSA public key")
		}
		return pub, nil
	default:
		// Fallback attempts for non-standard or missing PEM type labels.
		if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
			return pub, nil
		}
		if pub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
			return pub, nil
		}
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported public key PEM type %q: expected PUBLIC KEY or RSA PUBLIC KEY", block.Type)
	}
}

// maxKeyMaterialBytes caps key material read from disk by ResolveKeyBytes/ResolveKeyFile.
const maxKeyMaterialBytes = 1 << 20 // 1 MiB

// ResolveKeyBytes resolves key material provided either as an inline PEM string or a file path on disk.
// A value is treated as inline PEM only when encoding/pem can actually decode a block from it; a path
// that happens to contain "-----BEGIN" is still read from disk when the file exists. A value that
// contains "-----BEGIN" but cannot be decoded as PEM and does not name an existing file returns
// ErrInvalidParameter instead of a misleading "file not found" error. Material without a PEM marker is
// treated as a path and read from disk (at most maxKeyMaterialBytes). Use ParsePrivateKeyPEM or
// ParsePublicKeyPEM directly when the input is known to be inline PEM.
func ResolveKeyBytes(material string) ([]byte, error) {
	trimmed := strings.TrimSpace(material)
	if trimmed == "" {
		return nil, sentinelf(ErrEmptyKey, "key material cannot be empty")
	}
	if strings.Contains(trimmed, "-----BEGIN") {
		if block, _ := pem.Decode([]byte(trimmed)); block != nil {
			return []byte(trimmed), nil
		}
		if _, statErr := os.Stat(trimmed); statErr != nil {
			return nil, sentinelf(ErrInvalidParameter, "key material contains %q but is not a valid PEM block, and does not name an existing file; pass inline PEM or a file path", "-----BEGIN")
		}
	}
	return readKeyFile(trimmed)
}

// ResolveKeyFile reads key material from an explicit file path (at most maxKeyMaterialBytes).
// The path must resolve to a regular file; directories, FIFOs, devices, and sockets are rejected.
func ResolveKeyFile(path string) ([]byte, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, sentinelf(ErrInvalidParameter, "key file path cannot be empty")
	}
	return readKeyFile(trimmed)
}

func readKeyFile(path string) ([]byte, error) {
	// Lstat first so FIFOs, sockets, and devices are rejected before Open. A symlink
	// is resolved with Stat (key files are commonly mounted through symlinks), but the
	// path can still be swapped between Stat and Open. openKeyFile uses a non-blocking
	// open on Unix so even a FIFO swap cannot hang, and the opened descriptor is
	// re-validated below.
	info, err := os.Lstat(path)
	if err != nil {
		return nil, wrapIf(err, "failed to stat key file")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(path)
		if err != nil {
			return nil, wrapIf(err, "failed to stat key file target")
		}
	}
	if info.IsDir() {
		return nil, sentinelf(ErrInvalidParameter, "key file path is a directory: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, sentinelf(ErrInvalidParameter, "key file is not a regular file: %s", path)
	}
	if info.Size() > maxKeyMaterialBytes {
		return nil, sentinelf(ErrInvalidParameter, "key file too large: %d bytes (max %d)", info.Size(), maxKeyMaterialBytes)
	}

	f, err := openKeyFile(path) // #nosec G304 -- path is caller-supplied by design.
	if err != nil {
		return nil, wrapIf(err, "failed to open key file")
	}
	defer func() { _ = f.Close() }()

	opened, err := f.Stat()
	if err != nil {
		return nil, wrapIf(err, "failed to stat opened key file")
	}
	if !opened.Mode().IsRegular() {
		return nil, sentinelf(ErrInvalidParameter, "key file is not a regular file: %s", path)
	}
	// Stat and Open are separate system calls: a path swapped between them can
	// make the opened descriptor refer to a different file than the one whose
	// type and size were just validated. Confirm identity before using the data.
	if !os.SameFile(info, opened) {
		return nil, sentinelf(ErrInvalidParameter, "key file changed between stat and open: %s", path)
	}

	// Read at most maxKeyMaterialBytes+1 bytes so a file that grows after Stat cannot
	// exhaust memory; the extra byte detects the overflow without an unbounded read.
	data, err := io.ReadAll(io.LimitReader(f, maxKeyMaterialBytes+1))
	if err != nil {
		return nil, wrapIf(err, "failed to read key file")
	}
	if len(data) > maxKeyMaterialBytes {
		return nil, sentinelf(ErrInvalidParameter, "key file too large: exceeds max %d bytes", maxKeyMaterialBytes)
	}
	return data, nil
}

// LoadPrivateKey parses a private key from either an inline PEM string or a file path.
func LoadPrivateKey(material string) (crypto.PrivateKey, error) {
	data, err := ResolveKeyBytes(material)
	if err != nil {
		return nil, err
	}
	return ParsePrivateKeyPEM(data)
}

// LoadPublicKey parses a public key from either an inline PEM string or a file path.
func LoadPublicKey(material string) (crypto.PublicKey, error) {
	data, err := ResolveKeyBytes(material)
	if err != nil {
		return nil, err
	}
	return ParsePublicKeyPEM(data)
}

// ValidateRSAKeySize rejects nil RSA public keys and keys outside the supported
// [MinRSABits, MaxRSABits] range. All RSA signing, verification, and OAEP helpers
// apply this check, so keys parsed or loaded from disk cannot silently bypass the
// generation-time bounds. Too-weak keys wrap ErrInvalidKeySize; oversized keys wrap
// ErrInvalidParameter, mirroring GenerateRSAKeyPair.
func ValidateRSAKeySize(pub *rsa.PublicKey) error {
	if pub == nil || pub.N == nil {
		return sentinelf(ErrInvalidParameter, "RSA public key cannot be nil")
	}
	bits := pub.N.BitLen()
	if bits < MinRSABits {
		return sentinelf(ErrInvalidKeySize, "RSA key size %d bits is too weak: minimum is %d bits", bits, MinRSABits)
	}
	if bits > MaxRSABits {
		return sentinelf(ErrInvalidParameter, "RSA key size %d bits is too large: maximum is %d bits", bits, MaxRSABits)
	}
	return nil
}

// ValidateSignatureHash rejects weak or unavailable hash algorithms for digital
// signatures. MD5, SHA-1, and RIPEMD-160 are rejected; SHA-224 and the SHA-2 family
// (SHA-256/384/512 and their truncated variants) are accepted. This mirrors the
// policy already enforced for RSA-OAEP, so asymmetric operations do not silently
// accept weaker hashes than the rest of the module.
func ValidateSignatureHash(id crypto.Hash) error {
	switch id {
	case crypto.SHA224, crypto.SHA256, crypto.SHA384, crypto.SHA512, crypto.SHA512_224, crypto.SHA512_256:
		if !id.Available() {
			return sentinelf(ErrUnsupportedAlgorithm, "requested signature hash %s is not available", id)
		}
		return nil
	default:
		return sentinelf(ErrUnsupportedAlgorithm, "weak or unsupported signature hash %s: use SHA-224 or stronger", id)
	}
}

// isSupportedECDSACurve reports whether curve is one of the standard library
// P-256, P-384, or P-521 implementations. The check is by curve identity rather
// than Params().Name: a custom elliptic.Curve that merely reports a standard
// name is not the reviewed arithmetic implementation, so it is not accepted.
func isSupportedECDSACurve(curve elliptic.Curve) bool {
	switch curve {
	case elliptic.P256(), elliptic.P384(), elliptic.P521():
		return true
	default:
		return false
	}
}

// rejectRSAOptions rejects RSA-only options supplied for a non-RSA key, so a
// caller cannot believe a scheme constraint was applied when it was ignored.
func rejectRSAOptions(opts *RSASignatureOptions) error {
	if opts != nil {
		return sentinelf(ErrInvalidParameter, "RSA signature options are only valid for RSA keys")
	}
	return nil
}

// validateRSAOptions enforces that a non-nil options value pins an exact,
// supported scheme. nil opts keeps the documented default (RSA-PSS covers both
// signing and verification); PKCS#1 v1.5 must be requested explicitly. An empty
// or misspelled Scheme is rejected instead of silently defaulting, so a caller
// can never believe a scheme constraint was applied when it was not.
func validateRSAOptions(opts *RSASignatureOptions) error {
	if opts == nil {
		return nil
	}
	switch opts.Scheme {
	case RSASchemePSS, RSASchemePKCS1v15:
		return nil
	default:
		return sentinelf(ErrInvalidParameter, "invalid RSA signature scheme %q: use %q or %q", opts.Scheme, RSASchemePSS, RSASchemePKCS1v15)
	}
}

// SignPKCS1v15 signs a pre-hashed digest using RSA PKCS#1 v1.5.
// Weak hash selectors (MD5, SHA-1, RIPEMD-160) are rejected by ValidateSignatureHash;
// use SHA-224 or stronger.
func SignPKCS1v15(priv *rsa.PrivateKey, hash crypto.Hash, digest []byte) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "RSA private key cannot be nil")
	}
	if err := ValidateRSAKeySize(&priv.PublicKey); err != nil {
		return nil, err
	}
	if err := ValidateSignatureHash(hash); err != nil {
		return nil, err
	}
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, hash, digest)
	if err != nil {
		return nil, wrapIf(err, "RSA PKCS#1 v1.5 signing failed")
	}
	return sig, nil
}

// VerifyPKCS1v15 verifies an RSA PKCS#1 v1.5 signature over a pre-hashed digest.
// A mismatched signature returns (false, nil); configuration errors (for example an
// unavailable hash or a key that is too small) are returned to the caller.
func VerifyPKCS1v15(pub *rsa.PublicKey, hash crypto.Hash, digest, sig []byte) (bool, error) {
	if pub == nil {
		return false, sentinelf(ErrInvalidParameter, "RSA public key cannot be nil")
	}
	if err := ValidateRSAKeySize(pub); err != nil {
		return false, err
	}
	if err := ValidateSignatureHash(hash); err != nil {
		return false, err
	}
	err := rsa.VerifyPKCS1v15(pub, hash, digest, sig)
	if err != nil {
		if errors.Is(err, rsa.ErrVerification) {
			return false, nil
		}
		return false, wrapIf(err, "RSA PKCS#1 v1.5 verification failed")
	}
	return true, nil
}

// validatePSSOptionsHash rejects PSS options that select a hash different from the
// one the digest was produced with. crypto/rsa otherwise silently switches to
// opts.Hash, so a caller could sign or verify a SHA-256 digest with SHA-1
// parameters and bypass ValidateSignatureHash. A zero opts.Hash keeps the declared
// hash and is accepted.
func validatePSSOptionsHash(hash crypto.Hash, opts *rsa.PSSOptions) error {
	if opts == nil || opts.Hash == 0 || opts.Hash == hash {
		return nil
	}
	return sentinelf(ErrInvalidParameter, "RSA-PSS options hash %s does not match digest hash %s", opts.Hash, hash)
}

// SignPSS signs a pre-hashed digest using RSA-PSS.
// Weak hash selectors (MD5, SHA-1, RIPEMD-160) are rejected by ValidateSignatureHash;
// use SHA-224 or stronger. A caller-supplied opts.Hash must be zero or equal to hash.
func SignPSS(priv *rsa.PrivateKey, hash crypto.Hash, digest []byte, opts *rsa.PSSOptions) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "RSA private key cannot be nil")
	}
	if err := ValidateRSAKeySize(&priv.PublicKey); err != nil {
		return nil, err
	}
	if err := ValidateSignatureHash(hash); err != nil {
		return nil, err
	}
	if err := validatePSSOptionsHash(hash, opts); err != nil {
		return nil, err
	}
	sig, err := rsa.SignPSS(rand.Reader, priv, hash, digest, opts)
	if err != nil {
		return nil, wrapIf(err, "RSA-PSS signing failed")
	}
	return sig, nil
}

// VerifyPSS verifies an RSA-PSS signature over a pre-hashed digest.
// A mismatched signature returns (false, nil); configuration errors (for example an
// unavailable hash or a key that is too small) are returned to the caller.
// A caller-supplied opts.Hash must be zero or equal to hash.
func VerifyPSS(pub *rsa.PublicKey, hash crypto.Hash, digest, sig []byte, opts *rsa.PSSOptions) (bool, error) {
	if pub == nil {
		return false, sentinelf(ErrInvalidParameter, "RSA public key cannot be nil")
	}
	if err := ValidateRSAKeySize(pub); err != nil {
		return false, err
	}
	if err := ValidateSignatureHash(hash); err != nil {
		return false, err
	}
	if err := validatePSSOptionsHash(hash, opts); err != nil {
		return false, err
	}
	err := rsa.VerifyPSS(pub, hash, digest, sig, opts)
	if err != nil {
		if errors.Is(err, rsa.ErrVerification) {
			return false, nil
		}
		return false, wrapIf(err, "RSA-PSS verification failed")
	}
	return true, nil
}

// SignECDSA signs a pre-hashed digest using ECDSA, returning an ASN.1 DER-encoded signature.
// This low-level helper does not take a hash selector, so it accepts any non-empty digest and
// lets crypto/ecdsa apply the curve's truncation rules (FIPS 186-4 §6.4). Use Sign for ECDSA
// when you want the digest length to be enforced against the declared hash.
func SignECDSA(priv *ecdsa.PrivateKey, digest []byte) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "ECDSA private key cannot be nil")
	}
	if !isSupportedECDSACurve(priv.Curve) {
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported ECDSA curve: use P-256, P-384, or P-521")
	}
	if len(digest) == 0 {
		return nil, sentinelf(ErrInvalidParameter, "ECDSA digest must not be empty")
	}
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest)
	if err != nil {
		return nil, wrapIf(err, "ECDSA ASN.1 signing failed")
	}
	return sig, nil
}

// VerifyECDSA verifies an ASN.1 DER-encoded ECDSA signature over a pre-hashed digest.
// Like SignECDSA it has no hash selector, so any non-empty digest is accepted; use
// VerifySignature to bind the digest length to a declared hash.
func VerifyECDSA(pub *ecdsa.PublicKey, digest, sig []byte) (bool, error) {
	if pub == nil {
		return false, sentinelf(ErrInvalidParameter, "ECDSA public key cannot be nil")
	}
	if !isSupportedECDSACurve(pub.Curve) {
		return false, sentinelf(ErrUnsupportedAlgorithm, "unsupported ECDSA curve: use P-256, P-384, or P-521")
	}
	if len(digest) == 0 {
		return false, sentinelf(ErrInvalidParameter, "ECDSA digest must not be empty")
	}
	return ecdsa.VerifyASN1(pub, digest, sig), nil
}

// SignEd25519 signs a message using Ed25519 (Ed25519 signs the raw message directly).
// It returns an error if priv is not ed25519.PrivateKeySize bytes long.
func SignEd25519(priv ed25519.PrivateKey, message []byte) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, sentinelf(ErrInvalidKeySize, "invalid Ed25519 private key length: %d bytes (expected %d)", len(priv), ed25519.PrivateKeySize)
	}
	return ed25519.Sign(priv, message), nil
}

// VerifyEd25519 verifies an Ed25519 signature over a message.
// It returns an error if pub is not ed25519.PublicKeySize bytes long.
func VerifyEd25519(pub ed25519.PublicKey, message, sig []byte) (bool, error) {
	if len(pub) != ed25519.PublicKeySize {
		return false, sentinelf(ErrInvalidKeySize, "invalid Ed25519 public key length: %d bytes (expected %d)", len(pub), ed25519.PublicKeySize)
	}
	return ed25519.Verify(pub, message, sig), nil
}

// RSAScheme represents the RSA signature scheme.
type RSAScheme string

const (
	// RSASchemePSS represents the RSA Probabilistic Signature Scheme (PKCS#1 v2.1 / RFC 8017), the modern standard.
	RSASchemePSS RSAScheme = "PSS"
	// RSASchemePKCS1v15 represents the legacy RSA PKCS#1 v1.5 deterministic signature scheme.
	RSASchemePKCS1v15 RSAScheme = "PKCS1v15"
)

// DefaultRSASaltLength defines the default salt length for RSA-PSS signing.
// rsa.PSSSaltLengthEqualsHash causes the salt length to match the output length of the hash function (e.g. 32 bytes for SHA-256), conforming to RFC 8017 Section 8.1.
const DefaultRSASaltLength = rsa.PSSSaltLengthEqualsHash

// RSASignatureOptions configures RSA signature generation and verification.
type RSASignatureOptions struct {
	// Scheme selects PSS or PKCS#1 v1.5. When opts is non-nil this field must be
	// exactly RSASchemePSS or RSASchemePKCS1v15 for both signing and verification;
	// an empty or unknown value is rejected with ErrInvalidParameter. Pass nil opts
	// to get RSA-PSS for both signing and verification; verifying a PKCS#1 v1.5
	// signature requires an explicit Scheme.
	Scheme RSAScheme
	// SaltLength controls the PSS salt length when signing. The zero value means
	// DefaultRSASaltLength (salt length equals hash length). A positive value selects an
	// explicit salt length. rsa.PSSSaltLengthAuto (0) cannot be requested here because 0
	// is reserved for the default; call rsa.SignPSS directly for automatic salt length.
	// Verification uses rsa.PSSSaltLengthAuto unless SaltLength is non-zero.
	// SaltLength is ignored by PKCS#1 v1.5 (which is deterministic).
	SaltLength int
}

// DefaultRSASignatureOptions returns default options (RSA-PSS with SaltLength matching hash size).
func DefaultRSASignatureOptions() *RSASignatureOptions {
	return &RSASignatureOptions{
		Scheme:     RSASchemePSS,
		SaltLength: DefaultRSASaltLength,
	}
}

// Sign is a high-level digital signature function supporting RSA (RSA-PSS by default, RFC 8017), ECDSA (ASN.1), Ed25519,
// and any key implementing crypto.Signer (e.g. cloud KMS, Vault, or hardware HSM).
// For RSA and ECDSA, digest should be the pre-computed hash. For Ed25519, digest represents the message content.
// Optional RSASignatureOptions select RSASchemePKCS1v15 or custom PSS salt lengths; when opts is non-nil
// its Scheme must be exactly "PSS" or "PKCS1v15" (empty or unknown values are rejected), and nil opts
// selects RSA-PSS with DefaultRSASaltLength. Options are rejected for ECDSA/Ed25519 keys.
// The hash selector is validated with ValidateSignatureHash unless priv is Ed25519, which signs the
// message directly and ignores the selector.
func Sign(priv crypto.PrivateKey, hash crypto.Hash, digest []byte, opts *RSASignatureOptions) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "private key cannot be nil")
	}
	// Ed25519 signs the message itself and has no hash parameter; every other
	// algorithm must use SHA-224 or stronger.
	if !isEd25519Key(priv) {
		if err := ValidateSignatureHash(hash); err != nil {
			return nil, err
		}
	}

	switch k := priv.(type) {
	case *rsa.PrivateKey:
		if err := validateRSAOptions(opts); err != nil {
			return nil, err
		}
		if opts != nil && opts.Scheme == RSASchemePKCS1v15 {
			return SignPKCS1v15(k, hash, digest)
		}
		saltLen := DefaultRSASaltLength
		if opts != nil && opts.SaltLength != 0 {
			saltLen = opts.SaltLength
		}
		return SignPSS(k, hash, digest, &rsa.PSSOptions{SaltLength: saltLen, Hash: hash})
	case *ecdsa.PrivateKey:
		if err := rejectRSAOptions(opts); err != nil {
			return nil, err
		}
		if len(digest) != hash.Size() {
			return nil, sentinelf(ErrInvalidParameter, "ECDSA digest length %d does not match %s size %d", len(digest), hash, hash.Size())
		}
		return SignECDSA(k, digest)
	case ed25519.PrivateKey:
		if err := rejectRSAOptions(opts); err != nil {
			return nil, err
		}
		return SignEd25519(k, digest)
	default:
		if signer, ok := priv.(crypto.Signer); ok {
			pub := signer.Public()
			switch rpub := pub.(type) {
			case *rsa.PublicKey:
				if err := ValidateRSAKeySize(rpub); err != nil {
					return nil, err
				}
				if err := validateRSAOptions(opts); err != nil {
					return nil, err
				}
				var signerOpts crypto.SignerOpts = hash
				if opts == nil || opts.Scheme != RSASchemePKCS1v15 {
					saltLen := DefaultRSASaltLength
					if opts != nil && opts.SaltLength != 0 {
						saltLen = opts.SaltLength
					}
					signerOpts = &rsa.PSSOptions{SaltLength: saltLen, Hash: hash}
				}
				sig, err := signer.Sign(rand.Reader, digest, signerOpts)
				if err != nil {
					return nil, wrapIf(err, "crypto.Signer RSA signing failed")
				}
				return sig, nil
			case *ecdsa.PublicKey:
				if err := rejectRSAOptions(opts); err != nil {
					return nil, err
				}
				if !isSupportedECDSACurve(rpub.Curve) {
					return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported ECDSA curve: use P-256, P-384, or P-521")
				}
				if len(digest) != hash.Size() {
					return nil, sentinelf(ErrInvalidParameter, "ECDSA digest length %d does not match %s size %d", len(digest), hash, hash.Size())
				}
				sig, err := signer.Sign(rand.Reader, digest, hash)
				if err != nil {
					return nil, wrapIf(err, "crypto.Signer ECDSA signing failed")
				}
				return sig, nil
			case ed25519.PublicKey:
				if err := rejectRSAOptions(opts); err != nil {
					return nil, err
				}
				sig, err := signer.Sign(rand.Reader, digest, crypto.Hash(0))
				if err != nil {
					return nil, wrapIf(err, "crypto.Signer Ed25519 signing failed")
				}
				return sig, nil
			default:
				if err := rejectRSAOptions(opts); err != nil {
					return nil, err
				}
				sig, err := signer.Sign(rand.Reader, digest, hash)
				if err != nil {
					return nil, wrapIf(err, "crypto.Signer signing failed")
				}
				return sig, nil
			}
		}
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported private key type for signing: %T", priv)
	}
}

// isEd25519Key reports whether a private key is an Ed25519 key (either concrete or via crypto.Signer).
func isEd25519Key(priv crypto.PrivateKey) bool {
	if _, ok := priv.(ed25519.PrivateKey); ok {
		return true
	}
	if signer, ok := priv.(crypto.Signer); ok {
		if _, ok := signer.Public().(ed25519.PublicKey); ok {
			return true
		}
	}
	return false
}

// SignMessage hashes the message using hash and computes a digital signature with priv.
// For Ed25519, the message is signed directly without pre-hashing and the hash selector is ignored;
// otherwise hash must satisfy ValidateSignatureHash (SHA-224 or stronger).
// Optional RSASignatureOptions can be supplied for RSA private keys.
func SignMessage(priv crypto.PrivateKey, hash crypto.Hash, message []byte, opts *RSASignatureOptions) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "private key cannot be nil")
	}

	if isEd25519Key(priv) {
		return Sign(priv, crypto.Hash(0), message, opts)
	}

	if err := ValidateSignatureHash(hash); err != nil {
		return nil, err
	}
	h := hash.New()
	h.Write(message)
	digest := h.Sum(nil)

	return Sign(priv, hash, digest, opts)
}

// VerifySignature is a high-level digital signature verification function supporting RSA, ECDSA, and Ed25519.
// For RSA, nil opts verifies RSA-PSS only, with an auto-detected salt length. Pass
// RSASignatureOptions{Scheme: RSASchemePKCS1v15} explicitly to verify a legacy PKCS#1 v1.5
// signature. Non-nil opts must pin Scheme to exactly RSASchemePSS or RSASchemePKCS1v15; an
// empty or unknown Scheme is rejected with ErrInvalidParameter.
//
// Security Notice: nil opts never falls back between schemes, so a signature cannot be
// downgraded from PSS to PKCS#1 v1.5 by choosing its wire format. A caller that genuinely
// must accept both schemes should verify twice with explicit options and combine the results.
// The hash selector is validated with ValidateSignatureHash except for Ed25519 public keys.
func VerifySignature(pub crypto.PublicKey, hash crypto.Hash, digest, sig []byte, opts *RSASignatureOptions) (bool, error) {
	if pub == nil {
		return false, sentinelf(ErrInvalidParameter, "public key cannot be nil")
	}
	if _, isEd := pub.(ed25519.PublicKey); !isEd {
		if err := ValidateSignatureHash(hash); err != nil {
			return false, err
		}
	}

	switch k := pub.(type) {
	case *rsa.PublicKey:
		if opts == nil {
			// The nil-options default is RSA-PSS only: no scheme fallback, so a
			// PKCS#1 v1.5 signature can never be accepted by a PSS-pinned caller.
			return VerifyPSS(k, hash, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthAuto, Hash: hash})
		}
		switch opts.Scheme {
		case RSASchemePKCS1v15:
			return VerifyPKCS1v15(k, hash, digest, sig)
		case RSASchemePSS:
			saltLen := rsa.PSSSaltLengthAuto
			if opts.SaltLength != 0 {
				saltLen = opts.SaltLength
			}
			return VerifyPSS(k, hash, digest, sig, &rsa.PSSOptions{SaltLength: saltLen, Hash: hash})
		default:
			// An explicitly supplied options value must pin a scheme. Requiring a
			// non-empty, exactly matching Scheme keeps &RSASignatureOptions{} from
			// weakening policy.
			return false, validateRSAOptions(opts)
		}
	case *ecdsa.PublicKey:
		if err := rejectRSAOptions(opts); err != nil {
			return false, err
		}
		if len(digest) != hash.Size() {
			return false, sentinelf(ErrInvalidParameter, "ECDSA digest length %d does not match %s size %d", len(digest), hash, hash.Size())
		}
		return VerifyECDSA(k, digest, sig)
	case ed25519.PublicKey:
		if err := rejectRSAOptions(opts); err != nil {
			return false, err
		}
		return VerifyEd25519(k, digest, sig)
	default:
		if err := rejectRSAOptions(opts); err != nil {
			return false, err
		}
		return false, sentinelf(ErrUnsupportedAlgorithm, "unsupported public key type for verification: %T", pub)
	}
}

// VerifyMessageSignature hashes the message and verifies the digital signature against pub.
// Optional RSASignatureOptions can be supplied for RSA public keys.
func VerifyMessageSignature(pub crypto.PublicKey, hash crypto.Hash, message, sig []byte, opts *RSASignatureOptions) (bool, error) {
	if pub == nil {
		return false, sentinelf(ErrInvalidParameter, "public key cannot be nil")
	}

	if _, ok := pub.(ed25519.PublicKey); ok {
		return VerifySignature(pub, crypto.Hash(0), message, sig, opts)
	}

	if err := ValidateSignatureHash(hash); err != nil {
		return false, err
	}
	h := hash.New()
	h.Write(message)
	digest := h.Sum(nil)

	return VerifySignature(pub, hash, digest, sig, opts)
}

// SignString computes a digital signature over a data string and returns a base64-encoded signature.
// Optional RSASignatureOptions can be supplied for RSA private keys.
func SignString(priv crypto.PrivateKey, hash crypto.Hash, data string, opts *RSASignatureOptions) (string, error) {
	sig, err := SignMessage(priv, hash, []byte(data), opts)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyStringSignature verifies a base64-encoded digital signature over a data string.
// Optional RSASignatureOptions can be supplied for RSA public keys.
func VerifyStringSignature(pub crypto.PublicKey, hash crypto.Hash, data string, sigBase64 string, opts *RSASignatureOptions) (bool, error) {
	sigBytes, err := DecodeBase64(sigBase64)
	if err != nil {
		// A malformed signature encoding is caller input, not a verification
		// mismatch: classify it as an invalid parameter.
		return false, wrapSentinel(err, ErrInvalidParameter, "failed to decode base64 signature")
	}
	return VerifyMessageSignature(pub, hash, []byte(data), sigBytes, opts)
}

// validateOAEPHashID rejects weak or unsupported RSA-OAEP hashes.
// Only SHA-224 and the SHA-2 family (SHA-256/384/512 and their truncated variants)
// are accepted; MD5 and SHA-1 are rejected.
func validateOAEPHashID(id crypto.Hash) error {
	switch id {
	case crypto.SHA224, crypto.SHA256, crypto.SHA384, crypto.SHA512, crypto.SHA512_224, crypto.SHA512_256:
		if !id.Available() {
			return sentinelf(ErrUnsupportedAlgorithm, "RSA-OAEP hash %s is not available", id)
		}
		return nil
	default:
		return sentinelf(ErrUnsupportedAlgorithm, "weak or unsupported RSA-OAEP hash %s: use SHA-224 or stronger", id)
	}
}

// EncryptOAEPWithHash encrypts plaintext using RSA-OAEP (RFC 8017 / PKCS#1 v2.2) with an explicit
// crypto.Hash and label. It is the explicit-hash variant: the algorithm is never inferred from an
// implementation, so it is immune to standard-library internal reorganizations.
// Only SHA-224 or stronger hashes are accepted.
func EncryptOAEPWithHash(pub *rsa.PublicKey, hashID crypto.Hash, plaintext, label []byte) ([]byte, error) {
	if pub == nil {
		return nil, sentinelf(ErrInvalidParameter, "RSA public key cannot be nil")
	}
	if err := ValidateRSAKeySize(pub); err != nil {
		return nil, err
	}
	if err := validateOAEPHashID(hashID); err != nil {
		return nil, err
	}
	h := hashID.New()
	maxPlaintext := pub.Size() - 2*h.Size() - 2
	if len(plaintext) > maxPlaintext {
		return nil, sentinelf(ErrInvalidParameter, "plaintext size %d exceeds RSA-OAEP maximum allowable %d bytes for key size %d bits and hash size %d bytes",
			len(plaintext), maxPlaintext, pub.N.BitLen(), h.Size())
	}
	ciphertext, err := rsa.EncryptOAEP(h, rand.Reader, pub, plaintext, label)
	if err != nil {
		return nil, wrapIf(err, "RSA-OAEP encryption failed")
	}
	return ciphertext, nil
}

// DecryptOAEPWithHash decrypts ciphertext using RSA-OAEP (RFC 8017 / PKCS#1 v2.2) with an explicit
// crypto.Hash and label. priv can be *rsa.PrivateKey or any crypto.Decrypter (e.g. cloud KMS, HSM,
// or Vault); for crypto.Decrypter the hash is forwarded via *rsa.OAEPOptions, never inferred.
// The minimum RSA key size is enforced for *rsa.PrivateKey and for any crypto.Decrypter whose
// Public() returns an *rsa.PublicKey; other remote-key implementations must enforce the key size
// in their KMS policy. Only SHA-224 or stronger hashes are accepted.
func DecryptOAEPWithHash(priv crypto.PrivateKey, hashID crypto.Hash, ciphertext, label []byte) ([]byte, error) {
	if priv == nil {
		return nil, sentinelf(ErrInvalidParameter, "private key cannot be nil")
	}
	if err := validateOAEPHashID(hashID); err != nil {
		return nil, err
	}
	switch k := priv.(type) {
	case *rsa.PrivateKey:
		if err := ValidateRSAKeySize(&k.PublicKey); err != nil {
			return nil, err
		}
		plaintext, err := rsa.DecryptOAEP(hashID.New(), rand.Reader, k, ciphertext, label)
		if err != nil {
			// A local RSA-OAEP failure is deterministic: the key or the
			// ciphertext (or label) is wrong. Remote crypto.Decrypter backends
			// keep their own chain below, because their errors may be transient.
			return nil, wrapSentinel(err, ErrInvalidCiphertext, "RSA-OAEP decryption failed")
		}
		return plaintext, nil
	default:
		if decrypter, ok := priv.(crypto.Decrypter); ok {
			if rsaPublic, ok := decrypter.Public().(*rsa.PublicKey); ok {
				if err := ValidateRSAKeySize(rsaPublic); err != nil {
					return nil, err
				}
			}
			opts := &rsa.OAEPOptions{
				Hash:  hashID,
				Label: label,
			}
			plaintext, err := decrypter.Decrypt(rand.Reader, ciphertext, opts)
			if err != nil {
				return nil, wrapIf(err, "crypto.Decrypter RSA-OAEP decryption failed")
			}
			return plaintext, nil
		}
		return nil, sentinelf(ErrUnsupportedAlgorithm, "unsupported private key type for RSA-OAEP decryption: %T", priv)
	}
}

// EncryptOAEPString encrypts a plaintext string using RSA-OAEP (SHA-256) and returns standard Base64-encoded ciphertext.
// An optional label can be provided.
func EncryptOAEPString(pub *rsa.PublicKey, plaintext string, label []byte) (string, error) {
	ciphertext, err := EncryptOAEPWithHash(pub, crypto.SHA256, []byte(plaintext), label)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptOAEPString decodes a Base64-encoded ciphertext and decrypts it using RSA-OAEP (SHA-256).
// priv can be *rsa.PrivateKey or any crypto.Decrypter. An optional label can be provided.
func DecryptOAEPString(priv crypto.PrivateKey, ciphertextBase64 string, label []byte) (string, error) {
	rawCiphertext, err := DecodeBase64(ciphertextBase64)
	if err != nil {
		return "", wrapSentinel(err, ErrInvalidCiphertext, "failed to decode base64 ciphertext")
	}
	plaintext, err := DecryptOAEPWithHash(priv, crypto.SHA256, rawCiphertext, label)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}
