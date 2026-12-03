# Changelog

All notable changes to the `cryptoutil` module are documented in this file. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
module adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
(with `cryptoutil/vX.Y.Z` tags, as required by Go modules in a multi-module
repository).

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
