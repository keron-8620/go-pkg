# Changelog

All notable changes to the `cryptoutil` module are documented in this file. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
module adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
(with `cryptoutil/vX.Y.Z` tags, as required by Go modules in a multi-module
repository).

## Unreleased

### Fixed

- In-place file encryption/decryption (`EncryptFile(path, path)` and
  `DecryptFile(path, path)`) now rejects a path that is a symlink before opening
  the source. The atomic rename used to replace the link itself and leave the
  plaintext at the link target in place; callers must pass the resolved target
  path. A symlinked source with a distinct destination remains supported.
- `SignPSS` / `VerifyPSS` reject caller-supplied `rsa.PSSOptions` whose `Hash` is
  non-zero and differs from the digest hash, closing a path that could sign or
  verify a SHA-256 digest with SHA-1 parameters.
- `ValidateRSAKeySize` now enforces the documented maximum (`MaxRSABits`), so
  oversized keys loaded from disk or parsed from PEM fail like oversized
  generation requests.
- `LoadPrivateKey` / `LoadPublicKey` confirm with `os.SameFile` that the file
  opened for reading is still the one whose size and type were validated,
  detecting a swap between `Stat` and `Open`.
- HKDF helpers reject hash constructors with a 16- or 20-byte digest (MD5,
  SHA-1/RIPEMD-160), matching the weak-hash policy used for signatures and HMAC.
- Nil-receiver errors on the bcrypt/scrypt/Argon2id hashers now wrap
  `ErrInvalidParameter` (via the sentinel helper) instead of being bare errors.
- Documentation: `SECURITY.md` now describes the actual nil-`RSASignatureOptions`
  salt-length split (signing `SaltLengthEqualsHash`, verification
  `SaltLengthAuto`) and documents the Argon2id verification bounds.

## [0.2.0] - 2026-12-04

Security-hardening refactor based on a full evaluation. Breaking changes are
intentional (pre-1.0); see `MIGRATION.md` for call-site updates.

### Changed (breaking)

- `NewBcryptHasher` and `NewBcryptHasherWithLegacyTruncation` now return
  `(*BcryptHasher, error)` and validate the cost at construction time
  (`bcrypt.MinCost`..`MaxBcryptCost`) instead of producing a hasher that fails
  on first `Hash` call.
- Verification helpers with nil `RSASignatureOptions` now verify RSA-PSS only.
  The previous PSS→PKCS#1 v1.5 verification fallback (and its downgrade surface)
  is removed; PKCS#1 v1.5 verification requires an explicit
  `Scheme: RSASchemePKCS1v15`.
- scrypt and Argon2id derivation now both require salts in `[8, 1024]` bytes;
  `DeriveKeyFromBytes` previously accepted any non-empty salt.
- `AESGCMCipher.Block()` and `XChaCha20Poly1305Cipher.AEAD()` are renamed to
  `UnsafeBlock()` and `UnsafeAEAD()`. Both hand out the raw primitive, which lets
  callers encrypt with their own nonce and bypass the per-instance 2^32 nonce
  budget (AES-GCM) or reuse a nonce outright (XChaCha20-Poly1305); the `Unsafe`
  prefix and the doc comments now state that contract. Prefer
  `EncryptWithAAD`/`DecryptWithAAD`.

### Added

- `ErrTooManyChunks` and a decryption-side chunk ceiling (same 2^32 default as
  encryption), preventing unbounded work on attacker-supplied streams.
- Tests for bcrypt constructor validation, scrypt/Argon2id salt bounds,
  nil-opts PSS-only verification, and encryption/decryption chunk limits.

### Fixed

- AES-GCM nonce generation now happens before the usage counter is incremented,
  so a `crypto/rand` failure does not consume the per-key 2^32 budget.
- PHC verification rejects digests shorter than 16 bytes. Previously an
  attacker-supplied hash with a 1-byte digest made `VerifyString` derive to that
  length, so a wrong password matched with ~1/256 probability per attempt.
- Legacy scrypt hashes in the non-PHC `base64(salt||hash)` form now require a
  digest of at least 16 bytes, closing the same ~1/256 wrong-password acceptance
  that the PHC fix above closed. Regression test:
  `TestLegacyScryptVerificationRejectsTruncatedDigest`.
- `GenerateRandomKeyWithSize` rejects sizes below 16 bytes (and above the
  existing 16 MiB cap) with `ErrInvalidKeySize` instead of returning weak key
  material.
- `EncryptFile`/`DecryptFile` document that an existing `dstPath` is replaced
  and that abnormal termination during decryption can leave a plaintext
  `.grain-dec-tmp-*` file on disk.
- `EncryptStream*`/`DecryptStream*` reject a nil `src` or `dst` with
  `ErrInvalidParameter` instead of panicking inside `io.ReadFull`/`Write`;
  the README sentinel list now also documents `ErrTooManyChunks`.

### Performance

- Stream encryption swaps its two chunk buffers instead of copying 64 KiB per
  chunk.

### Documentation

- `EncryptStream` now warns that a mid-stream error leaves a partial but
  authenticated ciphertext prefix in `dst`; use `EncryptFile` for atomic install.
- Fixed `NewKeyManagerWithParams` doc (no nil parameter exists).
- Clarified that nil RSA options select PSS on both signing and verification.
- `SafeEqual`/`SafeEqualBytes` no longer claim constant time for inputs of
  different lengths (the length is observed), and `ZeroBytes` no longer calls
  `runtime.KeepAlive` a memory barrier; it is an optimizer liveness hint.
- Version references in README/README.en/SECURITY now state that `v0.1.2` is the
  newest tag while the 0.2.0 hardening refactor is already on `main`.

## [0.1.2] - 2026-12-04

Sentinel-precision release based on a re-evaluation. No file-format change and
no exported API signature change; ciphertext and KAT vectors remain compatible
with 0.1.0/0.1.1.

### Fixed

- `DecryptOAEPString` now classifies malformed Base64 ciphertext as
  `ErrInvalidCiphertext`, matching the documented contract for decrypt helpers.
- `DecryptOAEPWithHash` with a local `*rsa.PrivateKey` now wraps
  `ErrInvalidCiphertext` on decryption failure (wrong key, corrupted ciphertext,
  wrong label). Failures from a `crypto.Decrypter` backend (KMS/HSM) keep their
  own error chain, because those errors may be transient.
- `VerifyStringSignature` classifies a malformed Base64 signature as
  `ErrInvalidParameter` instead of a generic error, keeping it distinct from the
  `(false, nil)` verification-mismatch contract.
- `DecryptStreamWithAAD` no longer classifies every `io.ReadFull` error as
  `ErrInvalidCiphertext`: only an `io.EOF`/`io.ErrUnexpectedEOF` truncation does;
  transport failures keep their chain so `errors.Is` on the underlying error
  still works.

### Documentation

- `errors.go` now states which sentinel covers local RSA-OAEP decryption
  failures, Base64 failures on decrypt versus verification helpers, and the
  truncation-versus-transport-error split for stream reads.
- New `fixes_v012_test.go` locks the 0.1.2 behaviors: Base64 classification for
  decrypt vs. verify helpers, the local OAEP sentinel, the `crypto.Decrypter`
  error chain, and the stream transport-error vs. truncation split.

## [0.1.1] - 2026-12-04

Security/API-consistency release based on a package evaluation. No file-format
change; ciphertext and KAT vectors remain compatible with 0.1.0.

### Added

- `ErrNonceExhausted` sentinel and `MaxGCMEncryptionsPerKey` (2^32).
  `AESGCMCipher` counts encryptions per instance and refuses to exceed the
  NIST SP 800-38D random-nonce budget instead of only documenting it.
- `MaxBcryptPasswordLength` (72) and `MaxRandomBytes` (16 MiB) bounds, both
  returning `ErrInvalidParameter`.
- `NewBcryptHasherWithLegacyTruncation` as an explicit opt-in for verifying a
  legacy store whose hashes were produced from silently truncated passwords;
  the default hasher still rejects over-length input. New passwords must use
  `NewBcryptHasher`.
- `TestFileFormatKnownAnswers` stays untouched; new regression tests in
  `fixes_v011_test.go` cover the fixed behaviors (RSA option matrix, spoofed
  curve name, nonce budget under concurrency, bcrypt length, PEM detection,
  random bounds, rune padding, key manager constructor, AEAD authentication
  sentinels for both cipher families, nil-receiver guards, the formatted-hasher
  short-circuit in `VerifyStringAuto`, `IsValidHex` whitespace, and the
  per-stream chunk budget).

### Changed

- **Breaking:** `Sign` now requires a non-nil `*RSASignatureOptions` to carry an
  exact `Scheme` (`"PSS"` or `"PKCS1v15"`), matching `VerifySignature`; nil
  options keep the PSS default. `RSASignatureOptions.Scheme` docs updated.
- **Breaking:** `NewKeyManagerWithParams` returns `(*KeyManager, error)` and
  validates immediately; `KeyManager.Zero(key)` was removed (`ZeroBytes`).
- **Breaking:** `PadRight`/`PadLeft` count runes instead of bytes, matching
  `TruncateString`.
- **Breaking:** `GenerateECDSAKeyPair` uses the same implementation-identity
  curve check as signing, so a wrapper type reporting `P-256` no longer sneaks
  through.
- `HMACHasher.DigestSize` returns 0 for the zero value instead of 32.
- `ResolveKeyBytes` treats a value as inline PEM only when `pem.Decode`
  succeeds; ordinary paths containing `-----BEGIN` are read from disk, and a
  malformed inline value that is not an existing file now returns
  `ErrInvalidParameter` instead of a misleading "no such file" error.

### Fixed

- AEAD decryption now wraps `ErrInvalidCiphertext` for every authentication
  failure (corrupted tag, wrong key, wrong AAD) and the decrypt-string helpers
  wrap it for base64 decoding errors, matching the documented contract;
  previously only the "ciphertext too short" branch carried the sentinel.
  Regression tests cover both cipher families and both string helpers.
- Nil `*AESGCMCipher` / `*XChaCha20Poly1305Cipher` receivers return
  `ErrInvalidParameter` instead of panicking in `EncryptWithAAD`,
  `DecryptWithAAD`, and `Decrypt`.
- `VerifyStringAuto` rejects a raw digest with `ErrInvalidHashFormat` when the
  hasher reports `HashIsFormatted` (the PHC password hashers), instead of
  falling through to a digest-length probe that ran an expensive KDF.
- `EncryptStream` enforces the AES-GCM 2^32-chunk bound and fails with
  `ErrNonceExhausted` before a nonce can be reused within one stream.
- `IsValidHex` trims surrounding whitespace, matching `DecodeHex`.
- `ParsePrivateKeyPEM` now reports encrypted legacy PEM (`Proc-Type:
  4,ENCRYPTED`/`DEK-Info`) with `ErrUnsupportedAlgorithm` instead of a generic
  parse error.
- `ResolveKeyBytes` reports a PEM decoding problem for malformed inline key
  material instead of falling through to a file lookup. The diagnostic does not
  change the return type for valid paths or valid inline PEM.

### Documentation

- Corrected the empty/partial `RSASignatureOptions` wording (both directions
  reject), documented ECDSA low-level digest handling, the AES-GCM budget
  being per instance (one instance per key, do not copy the cipher), Windows
  `Chmod` not expressing `0600`, bcrypt's 72-byte limit and the legacy
  truncation opt-in, KDF interop bounds, encrypted-PEM rejection, malformed
  inline PEM diagnostics, and the fact that whole-file replay requires
  `*WithAAD` context. Aligned the README install example with the v0.1.1
  release line and documented `KeyManager` constructor validation ranges. Updated `README.md`,
  `README.en.md`, `SECURITY.md`, `MIGRATION.md`, and package docs.
- Clarified the sentinel contract in `errors.go`: predictable validation and
  authentication failures carry sentinels, AEAD and encrypted-stream
  authentication failures (including base64 decoding in the decrypt helpers)
  return `ErrInvalidCiphertext`, a non-matching signature returns `(false, nil)`,
  and I/O errors keep their underlying error chain.
- Documented that `VerifyStringAuto` accepts only the formatted form for a
  `HashIsFormatted` hasher, and that `IsValidHex` ignores surrounding whitespace.

## [0.1.0] - 2026-12-03

First tagged release.

### Added

- Sentinel errors for `errors.Is` classification: `ErrInvalidKey`,
  `ErrInvalidKeySize`, `ErrInvalidParameter`, `ErrUnsupportedAlgorithm`,
  `ErrEmptyKey`, `ErrInvalidHashFormat`, `ErrInvalidCiphertext`,
  `ErrUnsupportedFormat`, `ErrKeyIDMismatch`, `ErrNotRegularFile`,
  `ErrDirSyncAfterRename`. Every validation/authentication failure path now
  wraps one of these; the original message text is preserved after the sentinel
  prefix.
- **File format v1** (`FileVersion = 0x01`) with a 50-byte header: magic,
  version, reserved flags, 16-byte key ID, 16-byte HKDF salt, 12-byte base
  nonce. The whole header and the caller context are bound into every chunk's
  AAD; the frame length field records the ciphertext length. Documented in
  `FORMAT.md`.
- **Independent known-answer vectors**: `testdata/gen_kat.py` (Python
  `cryptography`) generates `testdata/fileformat_kat.json`, and
  `TestFileFormatKnownAnswers` checks the complete byte stream, key ID, chunk
  boundaries, decryption, and context mismatch. This replaces self-consistent
  round-trip testing as the only conformance check.
- **File key ID**: `DeriveKeyID` (`SHA-256("grain-file-key-id-v1" || 0x00 ||
  master)[:16]`), `SetKeyID`, `SetExpectedKeyID`, `KeyID`. The constructor
  defaults to the derived value; a decryptor can route to (or reject) a master
  key before any KDF/AEAD work, and a mismatch returns `ErrKeyIDMismatch`.
- `DigestSize()` on `SHA256Hasher`, `SHA512Hasher`, and `HMACHasher`;
  `VerifyStringAuto` uses it to verify with a single hash.
- `EncryptFile`/`DecryptFile` reject non-regular sources (directories, FIFOs,
  sockets, devices) with `ErrNotRegularFile` instead of blocking on `os.Open`
  (`openRegularSource`); Unix sources are opened non-blocking and re-validated
  with `fstat`, closing the stat/open TOCTOU window.
- `HMACHasher` is safe for concurrent `Hash` calls and concurrent `Zero`
  (`sync.RWMutex`).
- Tests: failure injection for stream/file encryption, sentinel classification,
  digest sizes, FIFO sources, key-ID behavior, format conformance, cross-build
  CI, `-race` HMAC test.
- Known-answer vectors expanded to 8: whole-chunk boundary cases
  (`two-full-chunks`, `full-final-chunk`), explicit key-ID header override,
  AES-128 and AES-192 master keys. `TestFileFormatKnownAnswersRejectsTampering`
  flips/truncates every header and frame field and asserts the documented
  sentinel.
- `FuzzEncryptDecryptRoundTrip` (encrypt → decrypt → tamper → reject) and
  `FuzzDecryptStream` now requires unclassified errors to fail the fuzz; both
  are wired into CI (10s smoke each).
- Coverage tests for `ValidateKeySize` classification, non-regular sources,
  cancelled contexts, and stream read/write failures.

### Changed

- **Breaking (pre-1.0 cleanup):** the file format is a single `v1`; there is no
  version selector. `NewAESFileEncryptor(key []byte)` is the only constructor.
  Legacy V1/V2/V3 ciphertext is not readable by this version.
- **Breaking:** `GenerateRandomString(length)` was renamed to
  `GenerateRandomBase64(byteLength)` and now returns unpadded URL-safe base64 of
  `byteLength` random bytes (the returned string is longer than `byteLength`).
- **Breaking:** asymmetric helpers take `opts *RSASignatureOptions` instead of
  `opts ...*RSASignatureOptions`, which silently ignored everything after the
  first option. `EncryptOAEPString`/`DecryptOAEPString` take `label []byte`
  instead of a variadic slice.
- **Breaking:** `VerifyStringSignature` and `DecryptOAEPString` accept all four
  base64 alphabets (Std, RawStd, URL, RawURL), matching `DecodeBase64`.
- **Breaking:** `PublicFromPrivate` is gone; use `PublicKey` /
  `ExtractPublicKey`.
- **Breaking:** the `HashString`/`VerifyString` methods on `HMACHasher`,
  `SHA256Hasher`, and `SHA512Hasher` are gone (they aliased the hex methods);
  use `HashHex`/`HashBase64` with `VerifyHex`/`VerifyBase64`.
  `VerifyStringAuto` and password hashers' `HashString`/`VerifyString` remain.
- **Breaking:** the deprecated package-level `VerifyString` alias is gone; use
  `VerifyStringAuto`.
- **Breaking:** `NewScryptHasherWithParams` returns `(*ScryptHasher, error)` and
  validates `saltLen/n/r/p/keyLen` in the constructor, matching
  `NewArgon2idHasherWithParams`.
- Sentinel wrapping is uniform across asymmetric, Ed25519, PEM, and
  file-encryption paths; `ValidateKeySize` reports an empty key as
  `ErrEmptyKey` rather than `ErrInvalidKeySize`, and an unknown algorithm as
  `ErrUnsupportedAlgorithm` before size checks.
- KDF parameters are bounded: scrypt N power-of-two in `[2, 1<<20]`, r/p <= 16
  and `128*N*r <= 128 MiB`; Argon2id memory `[1024, 262144]` KiB, time `[1, 10]`,
  threads `[1, 16]`, keyLen `[16, 1024]`; bcrypt cost is capped at
  `MaxBcryptCost = 14` during verification to prevent CPU denial of service.
- PHC parsing is strict: scrypt/Argon2id reject duplicate, unknown, or missing
  parameters, and the Argon2id six-field form must start with `v=`; malformed
  hashes return `ErrInvalidHashFormat`/`ErrUnsupportedFormat`.
- `VerifySignature` rejects an explicitly supplied empty
  `&RSASignatureOptions{}` instead of falling back to PSS→PKCS#1 v1.5 dual
  verification; ECDSA/Ed25519 reject RSA-only options.
- ECDSA accepts only the standard-library P-256/P-384/P-521 curve identities
  and digests whose length matches the declared hash. Signature hashing rejects
  MD5, SHA-1, and RIPEMD-160.
- `ExtractPublicKey` is implemented through `crypto.Signer` only.
- A directory-sync failure after a successful rename returns
  `ErrDirSyncAfterRename`; the destination file is already installed.
- `EncryptStream`/`DecryptStream` wipe their internal plaintext buffers on
  return; `ZeroBytes`/`Zero` remain documented as best-effort.
- AES-GCM and XChaCha20-Poly1305 decryption of too-short ciphertext returns
  `ErrInvalidCiphertext`; truncated frame payloads no longer leak a bare
  `io.ErrUnexpectedEOF`.
- `Argon2idHasher.Verify` and `ScryptHasher.Verify`/`VerifyBytes` keep the
  password as `[]byte` through the KDF, so caller buffers stay wipeable.

### Removed

- `AESFileEncryptor.SetVersion`, the V1/V2/V3 format constants, and
  `BlockProvider`-based construction (`NewFileEncryptor`).
- Raw-hasher `HashString`/`VerifyString` methods and the package-level
  `VerifyString` alias.
- `PublicFromPrivate` and the variadic option helpers.

### Fixed

- `(*BcryptHasher).Verify` panicked on a nil receiver after the max-cost field
  was added; it now returns an error like `Hash`.
- Package-level `EncryptFile`/`DecryptFile` and their AAD variants zero the
  per-call encryptor (and the copied master key) before returning.
- Regression tests for the nil hasher, RSA-options policy, custom-curve
  identity checks, scrypt PHC validation, and unknown file-version handling.
- `ScryptHasher.VerifyString` no longer panics on a negative embedded salt
  length (`slice bounds out of range`).
- Documented `VerifyStringAuto` encoding-detection semantics and the
  best-effort nature of `ZeroBytes`/`Zero`.

### Minimum Go version

`go 1.26.0`, inherited from `golang.org/x/crypto v0.59.0`. Lowering it requires
downgrading `x/crypto`.

## Release checklist (maintainers)

1. Move the `[Unreleased]` entries under a new version heading.
2. Commit, then tag from the repository root:
   `git tag cryptoutil/v0.1.0 && git push origin cryptoutil/v0.1.0`.
3. Verify the proxy serves the version:
   `go list -m github.com/keron-8620/go-pkg/cryptoutil@v0.1.0`.
