# cryptoutil

`cryptoutil` provides cryptographic building blocks commonly needed by Go services:
AEAD symmetric encryption, streaming file encryption, password hashing, key
derivation, message authentication, asymmetric keys/signatures, and secure helpers.

- AEAD: AES-GCM (128/192/256-bit keys) and XChaCha20-Poly1305 (`NewAESGCMCipher`,
  `NewXChaCha20Poly1305Cipher`).
- Streaming file/data encryption: `AESFileEncryptor` (64 KiB chunks, STREAM
  construction, atomic replace, `0600` on POSIX).
- Password hashing: Argon2id, scrypt, and bcrypt, in PHC format with
  constant-time comparison.
- Key derivation: HKDF (SHA-2 family only; MD5/SHA-1 are rejected) and
  `KeyManager` (scrypt / Argon2id).
- Message authentication: HMAC-SHA256/512, SHA-256/512.
- Asymmetric: RSA (2048-16384 bits, enforced for both generation and validation; OAEP/PSS/PKCS#1 v1.5), ECDSA P-256/384/521, and Ed25519
  key generation, encryption, signatures, and PEM/DER encoding.
- Random material, key generation, PEM/DER parsing, and best-effort wiping
  (`ZeroBytes`).

## Install

This repository is a multi-module repository (module path
`github.com/keron-8620/go-pkg/cryptoutil`). Sub-modules in such a repository must
be tagged with a module-prefixed tag (`cryptoutil/vX.Y.Z`) to resolve via
`go get`. The newest tag is `cryptoutil/v0.1.2` (the first tagged release was
`cryptoutil/v0.1.0`); the 0.2.0 hardening refactor (breaking, see
[CHANGELOG.md](CHANGELOG.md) and [MIGRATION.md](MIGRATION.md)) is already on
`main`, so switch to `@v0.2.0` once that tag is pushed:

```bash
go get github.com/keron-8620/go-pkg/cryptoutil@v0.1.2 # before the 0.2.0 tag
go get github.com/keron-8620/go-pkg/cryptoutil@v0.2.0 # once 0.2.0 is tagged
```

Pinning a commit (pseudo-version) also works for reproducible builds. The
minimum Go version is `go 1.26.0`
(inherited from `golang.org/x/crypto v0.59.0`'s own `go.mod`).

## Quick start

```go
import "github.com/keron-8620/go-pkg/cryptoutil"

key, err := cryptoutil.GenerateRandomKeyWithSize(32)
if err != nil {
	return err
}

// 1) AEAD
cipher, err := cryptoutil.NewAESGCMCipher(key)
if err != nil {
	return err
}
sealed, err := cipher.Encrypt([]byte("secret"))
plain, err := cipher.Decrypt(sealed)

// 2) Streaming file encryption (atomic, leaves no partial output)
enc, err := cryptoutil.NewAESFileEncryptor(key)
if err != nil {
	return err
}
if err := enc.EncryptFile(ctx, "plain.bin", "cipher.bin"); err != nil {
	return err
}
if err := enc.DecryptFile(ctx, "cipher.bin", "plain.out"); err != nil {
	return err
}

// 3) Password hashing
hasher := cryptoutil.NewArgon2idHasher()
stored, err := hasher.HashString("correct horse battery staple")
ok, err := hasher.VerifyString("correct horse battery staple", stored)

// 4) HMAC verification
mac, err := cryptoutil.NewHMACHasher(key[:32], cryptoutil.HMACSHA256)
digest, err := mac.Hash([]byte("message"))
ok, err = cryptoutil.VerifyStringAuto(mac, "message", "hex-or-base64-digest")
```

## Error classification

Every expected failure wraps a sentinel error, so `errors.Is` works while the
original message is preserved:

```go
_, err := cryptoutil.NewAESGCMCipher(make([]byte, 15))
if errors.Is(err, cryptoutil.ErrInvalidKeySize) {
	// bad key length
}

_, err = enc.EncryptFile(ctx, "/path/to/dir", "/tmp/out.enc")
if errors.Is(err, cryptoutil.ErrNotRegularFile) {
	// source is a directory, FIFO, or device
}
```

Sentinels: `ErrInvalidKey`, `ErrInvalidKeySize`, `ErrInvalidParameter`,
`ErrUnsupportedAlgorithm`, `ErrEmptyKey`, `ErrInvalidHashFormat`,
`ErrInvalidCiphertext`, `ErrNonceExhausted`, `ErrTooManyChunks`, `ErrUnsupportedFormat`,
`ErrKeyIDMismatch`, `ErrNotRegularFile`, `ErrDirSyncAfterRename`.

## Streaming file format

The byte-level format, layout, and known-answer vectors are defined in
[FORMAT.md](FORMAT.md). Key points:

- Single version `FileVersion = 0x01`. The 50-byte header is
  `magic GRNC | version | flags | 16-byte key ID | 16-byte HKDF salt | 12-byte base nonce`;
  the entire header is bound into every chunk's AAD.
- The subkey is `HKDF-SHA256(master, salt, "grain-file-encryption-v1")`. The key
  ID is `SHA-256("grain-file-key-id-v1" || 0x00 || master)` truncated to 16
  bytes: it lets a decryptor route to (or reject) the right master key before
  any KDF work, and defaults to the derived value unless `SetKeyID` overrides it.
- Chunks are 64 KiB; the per-chunk nonce is the base nonce XOR the chunk index,
  and each chunk's AAD carries the header, chunk index, and an is-final flag, so
  chunk reordering, insertion, within-stream chunk replay, and truncation are
  rejected. Whole-file substitution or rollback under one master key is not
  detectable from the format alone: bind context with the `*WithAAD` APIs.
- A frame is `isLast(1) | chunkLen(4) | ciphertext`, where `chunkLen` is the
  ciphertext length including the 16-byte GCM tag; every non-final frame must
  hold exactly the ciphertext of a full 64 KiB plaintext chunk.
- Trailing bytes after the final frame, missing final frames, and corrupt
  frame headers/payloads all return `ErrInvalidCiphertext`; `DecryptFile` never
  leaves a file at the destination on failure.
- `EncryptFile`/`DecryptFile` require a regular source (symlinks are followed)
  and reject FIFOs and devices so `os.Open` cannot block.
- Optional context binding: `EncryptStreamWithAAD`/`DecryptStreamWithAAD` (and
  `EncryptFileWithAAD`/`DecryptFileWithAAD`) also authenticate caller context
  such as the path or record ID. The context is not stored in the ciphertext,
  so decryption must supply exactly the same bytes; this prevents whole-file
  substitution and rollback under one shared master key.
- Rotating the master key means re-encrypting data; the key ID lets a
  deployment that keeps old and new keys reject mismatched ciphertexts via
  `SetExpectedKeyID`.

## Security notes

- Use `[]byte` for passwords/keys and wipe them with `ZeroBytes`. Go strings
  are immutable. Wiping is best-effort: it cannot reach `string` copies,
  runtime-held data, or expanded AES key schedules.
- bcrypt accepts `[bcrypt.MinCost, MaxBcryptCost]` (=14). The constructors
  (`NewBcryptHasher`, `NewBcryptHasherWithLegacyTruncation`) validate the cost
  and return `ErrInvalidParameter`; verification also rejects a hash whose
  embedded cost exceeds the limit with `ErrInvalidParameter`,
  preventing a cost=31 hash from burning CPU. To verify a legacy store with a
  higher cost, raise the verification ceiling explicitly with
  `NewBcryptHasherWithMaxCost` and re-hash on successful login; the default
  stays 14. bcrypt consumes only the first 72 bytes, so `Hash`/`Verify` reject
  longer input with `ErrInvalidParameter` instead of truncating
  (`MaxBcryptPasswordLength`). A legacy store that already holds hashes of
  truncated passwords can opt in to truncation with
  `NewBcryptHasherWithLegacyTruncation` (verification of old data only;
  re-hash with `NewBcryptHasher` on successful login).
- Signature hashing uses `ValidateSignatureHash`: MD5, SHA-1, and RIPEMD-160
  are refused; SHA-224 and the SHA-2 family are accepted (Ed25519 signs the
  message directly). ECDSA accepts only the standard-library P-256/P-384/P-521
  instances (the generator now uses the same identity check, so a wrapper that
  reports a standard name is rejected). `Sign`/`VerifySignature` require the
  digest length to match the declared hash; the low-level `SignECDSA`/
  `VerifyECDSA` have no hash selector and accept any non-empty digest per
  FIPS 186-4 truncation. Non-nil `RSASignatureOptions` must pin `Scheme` to
  exactly `"PSS"` or `"PKCS1v15"` for both signing and verification; nil opts
  selects PSS on both paths. Signing uses a salt length equal to the hash
  length (`DefaultRSASaltLength`) while verification auto-detects the salt
  length. A caller-supplied `rsa.PSSOptions.Hash` must be zero or match the
  declared hash, otherwise `ErrInvalidParameter` is returned. PKCS#1 v1.5
  verification must be requested explicitly.
- Hash-string encoding: use `HashHex`/`HashBase64` explicitly; `HashStringAuto`
  returns PHC/bcrypt strings for password hashers and base64 otherwise. The
  password hashers' `HashString`/`VerifyString` handle PHC/bcrypt strings;
  HMAC/SHA hashers no longer expose `HashString`/`VerifyString` - use
  `HashHex`/`HashBase64` with `VerifyHex`/`VerifyBase64` (or `VerifyStringAuto`).
- PHC parsing is strict: scrypt/Argon2id reject duplicate, unknown, or missing
  parameters, and the argon2 six-field form must start with `v=`. Stream writes
  reject short writes (`n < len(p)` with a nil error) with `io.ErrShortWrite`,
  and `EncryptStream` wipes its internal plaintext buffers on return.
- AES-GCM with a 96-bit random nonce should rotate keys after roughly 2^32
  encryptions, or use XChaCha20-Poly1305's 192-bit nonce. `AESGCMCipher` enforces
  this budget per instance: once `MaxGCMEncryptionsPerKey` encryptions have been
  performed it returns `ErrNonceExhausted`. The counter is per instance: use
  exactly one instance per key, do not copy the cipher value after first use,
  and retire it when the key rotates.
- On POSIX, encrypted files are created with `Chmod(0600)`. On Windows,
  `os.Chmod` can only toggle the read-only bit, so the temp file inherits the
  destination directory's ACL; protect that directory instead.
- Interop bounds for password hashing/KDFs: bcrypt cost <=14 (raisable
  explicitly) and passwords <=72 bytes; Argon2id requires `v=19` with
  m in [1 MiB,256 MiB], t in [1,10], p in [1,16]; scrypt requires N<=2^20,
  r<=16, p<=16 and 128*N*r<=128 MiB; PHC parsing rejects duplicate/unknown
  parameters. Hashes produced outside these bounds cannot be verified; this is
  deliberate DoS hardening.
- Encrypted PEM private keys (RFC 1423 `Proc-Type: 4,ENCRYPTED` or PKCS#8
  `ENCRYPTED PRIVATE KEY`) are rejected by `ParsePrivateKeyPEM` with
  `ErrUnsupportedAlgorithm`: the package never prompts for or accepts a
  passphrase, so decrypt the key first.
- See [SECURITY.md](SECURITY.md) for the full policy, and
  [MIGRATION.md](MIGRATION.md) for breaking changes.

## Verifying locally

```bash
make test     # go test -race -coverprofile
make lint     # golangci-lint
make vuln     # govulncheck
make check    # all of the above
```

The module keeps statement coverage at 90% or higher; the test suite includes
171 tests, fuzz targets (including an encrypt/decrypt round-trip fuzz), and failure-injection tests for the file format.
Format conformance is checked against independent vectors:
`testdata/gen_kat.py` (Python `cryptography`) writes
`testdata/fileformat_kat.json`, which `TestFileFormatKnownAnswers` compares
byte-for-byte. Regenerate with `python3 testdata/gen_kat.py`.

## License

See the repository root for licensing information.
