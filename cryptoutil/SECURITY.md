# Security Policy

## Supported Versions

`cryptoutil` is a pre-1.0 module. Releases are published as `cryptoutil/vX.Y.Z`
tags (a multi-module repository requires the module prefix) and are listed in
[CHANGELOG.md](CHANGELOG.md). Security fixes are applied to `main` and, when a
release exists, backported to the latest tagged minor version; the newest tag is
`cryptoutil/v0.1.2`, and the 0.2.0 hardening refactor on `main` becomes the
supported line when `cryptoutil/v0.2.0` is tagged. There are no maintained
branches for older minors. Pin a tag or a specific commit
(pseudo-version) for reproducible builds.

## Reporting a Vulnerability

Please **do not** open a public issue for a suspected vulnerability. Report it privately
to the repository maintainer (see the module repository at
`github.com/keron-8620/go-pkg`) with:

- the affected function or file (for example `cryptoutil/file.go:DecryptStream`),
- a minimal reproducer or failing test,
- the impact you believe is possible, and
- the version/commit you tested.

You should receive an acknowledgement within a few business days. Please allow a
reasonable disclosure window while a fix is prepared.

## Design Notes Relevant to Review

- All encryption is authenticated (AES-GCM with 128/192/256-bit keys, or
  XChaCha20-Poly1305); unauthenticated
  ciphertext is never written to a destination by `DecryptFile` (it writes to a temporary
  file and renames atomically).
- Key derivation uses Argon2id, scrypt, or bcrypt through `golang.org/x/crypto`; no
  primitives are implemented in this module.
- Password-hash and KDF parameters are bounded to prevent memory/CPU denial of service.
  This includes a maximum bcrypt cost of `MaxBcryptCost` (14): `BcryptHasher.Verify`
  rejects hashes whose embedded cost exceeds it, since bcrypt itself accepts up to 31
  and would otherwise expand 2^cost Blowfish rounds. A deployment that must verify a
  legacy store with a higher cost can raise the verification ceiling explicitly with
  `NewBcryptHasherWithMaxCost` and re-hash on successful login; the default remains 14.
  Both bcrypt constructors validate the requested cost immediately and return
  `ErrInvalidParameter` for out-of-range values.
  bcrypt consumes only the first 72 bytes of a password, so `Hash` and `Verify` reject
  longer input with `ErrInvalidParameter` (`MaxBcryptPasswordLength`) instead of
  silently truncating. A legacy store that already contains hashes of truncated
  passwords can opt in explicitly with `NewBcryptHasherWithLegacyTruncation`
  (verification only; re-hash on successful login); the default remains reject.
  Interop bounds are deliberate policy limits for externally produced hashes:
  when verifying an Argon2id PHC hash the verifier enforces `v=19` with
  m in [1 MiB, 256 MiB], t in [1, 10], p in [1, 16]; scrypt requires N <= 2^20,
  r <= 16, p <= 16 and 128*N*r <= 128 MiB; PHC parsers reject duplicate or unknown
  parameters. Hashes generated outside these bounds cannot be verified.
- Passwords, derived keys, and temporary DER buffers are wiped with `ZeroBytes` where the
  API returns material to the caller; wiping is best-effort (it cannot reach string
  copies, the runtime, or expanded AES key schedules), and callers remain responsible
  for wiping their own copies. Password `Verify([]byte, []byte)` paths keep the
  credential as bytes through the KDF rather than converting it to a string.
- Digital signatures reject weak hashes (`ValidateSignatureHash`): MD5, SHA-1, and
  RIPEMD-160 are refused for RSA/ECDSA signing and verification, matching the
  RSA-OAEP policy. ECDSA keys are restricted to the standard-library
  P-256/P-384/P-521 curve instances (matched by identity, not by self-reported
  name); the generator applies the same identity check, so a wrapper type that
  reports a standard name is rejected. `Sign`/`VerifySignature` require the digest
  length to match the declared hash; the low-level `SignECDSA`/`VerifyECDSA` take
  no hash selector and accept any non-empty digest, truncating per FIPS 186-4, as
  their documentation states. Callers can still pass an explicit RSA scheme when
  interoperating with legacy systems at their own risk, but RSA options are
  rejected for ECDSA/Ed25519 keys. When `RSASignatureOptions` is non-nil its
  `Scheme` must be exactly `"PSS"` or `"PKCS1v15"` on both the signing and the
  verification path: an empty, mis-cased, or misspelled scheme is rejected rather
  than silently defaulting. Passing nil options selects RSA-PSS for signing and
  verification. Signing uses `DefaultRSASaltLength`
  (`rsa.PSSSaltLengthEqualsHash`, so the salt length equals the hash length);
  verification accepts any salt length (`rsa.PSSSaltLengthAuto`). A
  caller-supplied `rsa.PSSOptions.Hash` must be zero or equal to the declared
  hash: a mismatch (for example a SHA-1 option on a SHA-256 digest) is rejected
  with `ErrInvalidParameter` instead of silently honouring a weaker hash.
  PKCS#1 v1.5 must be requested explicitly with `Scheme: RSASchemePKCS1v15`.
- AES-GCM with a 96-bit random nonce must rotate keys near 2^32 invocations
  (NIST SP 800-38D). `AESGCMCipher` enforces this per instance and returns
  `ErrNonceExhausted` after `MaxGCMEncryptionsPerKey` encryptions. The counter is
  per object, so use exactly one instance per key and do not copy the cipher
  value after first use: each copy would otherwise start its own 2^32 budget and
  the aggregate bound would be silently violated.
- `ResolveKeyBytes` treats material as inline PEM only when `pem.Decode`
  succeeds. A value containing `-----BEGIN` that cannot be decoded and does not
  name an existing file returns `ErrInvalidParameter`, rather than a misleading
  "no such file" error from the path fallback.
- Encrypted PEM private keys (RFC 1423 `Proc-Type: 4,ENCRYPTED`/`DEK-Info`, or
  PKCS#8 `ENCRYPTED PRIVATE KEY`) are rejected by `ParsePrivateKeyPEM` with
  `ErrUnsupportedAlgorithm`; the package never accepts a passphrase.
- The file format is a single `v1` (see [FORMAT.md](FORMAT.md)): a 50-byte header
  (magic, version, reserved flags, 16-byte key ID, 16-byte HKDF salt, 12-byte base
  nonce) is authenticated as a prefix of every chunk's AAD, and a fresh per-file
  subkey is derived with HKDF-SHA256. Header tampering, cross-stream header splicing,
  chunk reordering, block insertion, chunk-level replay, and truncation therefore fail
  authentication. Streams and files can additionally authenticate caller context with
  `EncryptStreamWithAAD`/`EncryptFileWithAAD`, binding the stream to a path, record
  ID, or version and defeating whole-file substitution and rollback under a shared
  master key; the format alone cannot distinguish two valid files.
- On POSIX systems the temporary output is created with `Chmod(0600)`. Windows
  `os.Chmod` only controls the read-only attribute and cannot express 0600, so the
  file inherits the destination directory's ACL; deployments on Windows must
  protect the directory instead.
- The header carries a 16-byte key ID derived from the master key
  (`SHA-256("grain-file-key-id-v1" || 0x00 || master)[:16]` by default). It is a
  public routing tag: a decryptor can select the right key, or reject the stream
  before any KDF/AEAD work with `SetExpectedKeyID` (`ErrKeyIDMismatch`). It does not
  leak key material and rotations still require re-encryption.
- Byte-level correctness is pinned by independent known-answer vectors generated by
  `testdata/gen_kat.py` (Python `cryptography`) and checked by
  `TestFileFormatKnownAnswers`; any format change must update `FORMAT.md`, the
  generator, and the JSON together.

## Scope

This policy covers the `cryptoutil` module only. Vulnerabilities in the Go standard
library or `golang.org/x/crypto` should be reported to the Go security team.
