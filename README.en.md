# go-pkg

A general-purpose Go library, organized as a multi-module repository with several independently importable modules, including `archive`, `cryptoutil` and `errorx`.

## Modules

| Module | Import path | Description |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | Secure archiving: zip and tar.gz compression/extraction, single-top-level-directory validation, path traversal and symlink protections, atomic commits, entry/size/path-depth quotas, include/exclude filters |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | Cryptography and security utilities: AES-GCM, XChaCha20-Poly1305, Argon2id, bcrypt, scrypt, HKDF, HMAC, SHA-256/512, RSA/ECDSA asymmetric encryption and signing, key generation, random password generation, streaming file encryption |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | Structured business error codes and error handling: code ranges and HTTP status mapping, error wrapping with stack traces, database error mapping, web response rendering and panic recovery; see [errorx/README.md](errorx/README.md) |

## Repository layout

```
go-pkg/
├── archive/            # secure archiving module
├── cryptoutil/         # cryptography and security module
├── errorx/             # business error codes and error handling module
├── LICENSE             # Apache License 2.0
├── README.md
└── README.en.md
```

## Requirements

- Go `1.27.4` (declared by every `go.mod`; the code uses newer features such as `errors.AsType`).
- Static analysis tools must be built with Go 1.27: `golangci-lint` 2.15.0 and similar binaries built with older Go versions cannot load this repository (they fail with `package requires newer Go version`). Use a lint toolchain matching the Go version, or rely on `go vet`.

## Installation

Every module declares its full import path `github.com/keron-8620/go-pkg/<module>`, so each can be installed on its own:

```bash
go get github.com/keron-8620/go-pkg/errorx@latest
go get github.com/keron-8620/go-pkg/cryptoutil@latest
go get github.com/keron-8620/go-pkg/archive@latest
```

When working inside this repository you can build each module directly; to share code across modules, add them to a `go.work` workspace:

```bash
git clone https://github.com/keron-8620/go-pkg.git
cd go-pkg/archive && go build ./...    # every module directory has its own go.mod
```

> Each module directory declares its own import path in `go.mod`; to share code across modules, add them to a `go.work` workspace.

## Quick start

### errorx

```go
import (
	"github.com/keron-8620/go-pkg/errorx"
)

func loadUser(id string) error {
	if id == "" {
		return errorx.New(errorx.CodeMissingParam, "user id is required")
	}
	row, err := queryUser(id)
	if err != nil {
		// gorm.ErrRecordNotFound, driver text patterns, etc. are mapped uniformly
		return errorx.FromDBError(err, "query user failed")
	}
	_ = row
	return nil
}

// Write a uniform JSON response from a web framework context.
// 5xx errors are logged automatically (disable with errorx.SetAutoLog(false)).
func handle(c ResponseContext) {
	if err := loadUser("u-1"); err != nil {
		errorx.RespondWithError(c, err) // {"code":10404,"msg":"请求的资源不存在"}
	}
}
```

### archive

```go
import "github.com/keron-8620/go-pkg/archive"

err := archive.Zip("dist", "dist.zip")                              // compress a directory into a zip
err = archive.TarGz("dist", "dist.tar.gz")                          // compress a directory into a tar.gz
err = archive.Unzip("dist.zip", "out")                              // extract; failures leave no partial output
top, err := archive.ValidateSingleDirZip("dist.zip")                // validate a single top-level directory
```

Behavior and security constraints:

- Extraction first writes every entry into a temporary directory next to the destination, then renames or merges it into place; a missing source or failed validation leaves the destination untouched.
- Absolute paths, `..` segments, Windows drive prefixes and NUL bytes are rejected. Parent directories are `Lstat`-checked segment by segment and the final file is opened with `O_NOFOLLOW`, so pre-existing symlinks cannot redirect writes outside the extraction root (a TOCTOU window remains between check and open; the destination should only be writable by trusted processes).
- Symlinks are preserved by default after validating that their targets stay inside the extraction root; use `WithSymlinks(archive.SymlinkSkip)` to skip them or `archive.SymlinkError` to reject them. Safe hardlinks are restored; FIFOs, device nodes and other unsupported entries return `ErrUnsupportedEntryType`.
- Defaults: 100 MiB per file, 10000 entries, 1 GiB total extracted size, path depth 100. Tune with `WithMaxFileSize`, `WithMaxFiles`, `WithMaxTotalSize` and `WithMaxExtractPathDepth`.
- `WithExcludePatterns`, `WithIncludeOnly` and `WithAllowedExtensions` apply to both compression and extraction; a pattern without `/` matches the entry basename, otherwise it matches the full relative path.
- Archive files are created with mode `0600`, extracted files `0600`, directories `0750`; `WithPreserveExecutable(true)` keeps the executable bit, and `WithArchiveFileMode` / `WithExtractFileMode` / `WithExtractDirMode` override the defaults.

### cryptoutil

```go
import "github.com/keron-8620/go-pkg/cryptoutil"

key, err := cryptoutil.GenerateRandomKeyWithSize(32)      // 32-byte random key
if err != nil { ... }

encryptor, err := cryptoutil.NewFileEncryptor(key)        // AES-GCM streaming file encryption
if err != nil { ... }
err = encryptor.EncryptFile(ctx, "plain.bin", "cipher.bin")

pwd, err := cryptoutil.GeneratePassword(16)               // random password
```

Behavior and security constraints:

- Derived key length is limited to 16–1024 bytes; scrypt salt length is 8–1024 bytes, N must be a power of two and memory use is capped at 128 MiB. Out-of-range parameters return an error instead of panicking.
- `HMACHasher` copies the key on construction, so callers may `ZeroBytes` the original key immediately; `AESFileEncryptor.Zero` invalidates both V1 and V2 encryption paths.
- Streaming decryption requires EOF immediately after the final authenticated chunk; any trailing bytes are reported as an error (`DecryptStream` / `DecryptFile`).
- `ResolveKeyBytes` treats input containing `-----BEGIN` as inline PEM; otherwise it is read as a file path (`Stat`-checked, 1 MiB limit, directories rejected). `ResolveKeyFile` is available for explicit file input.
- RSA-OAEP accepts only standard-library SHA-224 or stronger hashes (SHA-256/384/512 and truncated variants); MD5 and SHA-1 are rejected. Use `EncryptOAEPWithHash` / `DecryptOAEPWithHash`, which take an explicit `crypto.Hash`.
- Migration note: the constructor-based `EncryptOAEP` / `DecryptOAEP` (taking `func() hash.Hash`) were removed; use the `…WithHash` functions above. The `EncryptOAEPString` / `DecryptOAEPString` helpers are unchanged.
- `VerifyString` returns an error for unrecognized encodings; pure hexadecimal input of 32+ characters is treated strictly as hex.

## Testing and quality checks

```bash
# run inside any module directory (shown for archive; other modules are the same)
cd archive
gofmt -l .
go vet ./...
go test -race ./...
go test -cover ./...   # coverage
```

## License

[Apache License 2.0](LICENSE)

