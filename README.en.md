# go-pkg

A general-purpose Go library, organized as a multi-module repository with several independently importable modules, including `archive`, `cryptoutil`, `errorx`, `fileutils` and `serializer`.

## Modules

| Module | Import path | Description |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | Secure archiving: zip and tar.gz compression/extraction, single-top-level-directory validation, path traversal and symlink protections, atomic commits, entry/size/path-depth quotas, include/exclude filters |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | Cryptography and security utilities: AES-GCM, XChaCha20-Poly1305, Argon2id, bcrypt, scrypt, HKDF, HMAC, SHA-256/512, RSA/ECDSA asymmetric encryption and signing, key generation, random password generation, streaming file encryption |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | Structured business error codes and error handling: code ranges and HTTP status mapping, error wrapping with stack traces, database error mapping, web response rendering and panic recovery; see [errorx/README.md](errorx/README.md) |
| `fileutils` | `github.com/keron-8620/go-pkg/fileutils` | File and directory utilities: copy, move, remove, mkdir, atomic writes, secure private-key I/O, path validation and recursive listing; see [fileutils/README.md](fileutils/README.md) |
| `serializer` | `github.com/keron-8620/go-pkg/serializer` | JSON/YAML serialization and file I/O: functional options, atomic writes, size limits, cooperative cancellation, symlink and permission handling, unified Result; see [serializer/README.md](serializer/README.md) |

## Repository layout

```
go-pkg/
├── archive/            # secure archiving module
├── cryptoutil/         # cryptography and security module
├── errorx/             # business error codes and error handling module
├── fileutils/          # file and directory utilities module
├── serializer/         # JSON/YAML serialization and file I/O module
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
go get github.com/keron-8620/go-pkg/fileutils@latest
go get github.com/keron-8620/go-pkg/serializer@latest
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
err = archive.Unzip("dist.zip", "out")                              // extract; existing destinations are rolled back on failure
top, err := archive.ValidateSingleDirZip("dist.zip")                // validate a single top-level directory
```

Behavior and security constraints:

- Extraction first writes every entry into a temporary directory next to the destination. If the destination does not exist it is renamed into place; if it exists, it is first backed up and any entries not overwritten by the archive are merged back after a successful commit. Any failure rolls the destination back to its original state.
- On commit, archive contents win: a directory in the archive replaces an existing file of the same name, and only an existing directory clashing with an archive file returns `ErrDestinationConflict`. Rollback covers in-process errors only: no fsync is performed, so crashes, power loss and the Windows "delete then rename" replacement window are outside the atomicity guarantee.
- Absolute paths, any `..` segment (including forms such as `a/../b` that stay inside the root after cleaning), Windows drive prefixes and NUL bytes are rejected. On Windows, embedded colons (NTFS alternate data streams), trailing dots/spaces and device names (CON, NUL, COM1, ...) are rejected as well. Parent directories are `Lstat`-checked segment by segment and the final file is opened with `O_NOFOLLOW`, so pre-existing symlinks cannot redirect writes outside the extraction root (a TOCTOU window remains between check and open; the destination should only be writable by trusted processes).
- Symlinks are preserved by default after validating that their targets stay inside the extraction root; use `WithSymlinks(archive.SymlinkSkip)` to skip them or `archive.SymlinkError` to reject them. Compression can reject links escaping the archive with `WithRejectEscapingSymlinks(true)`. Hardlinks are resolved after all entries have been processed, so tarballs that reference a target appearing later are supported; a missing target (or one skipped by filters) returns `ErrMissingHardlinkTarget` and fails the whole extraction. FIFOs, device nodes and other unsupported entries return `ErrUnsupportedEntryType`.
- Defaults: 100 MiB per file, 10000 entries (directories and links included), 1 GiB total extracted size, path depth 100. Structural validation honours the same entry-count, per-file, total-size and context limits. A zero value means unlimited; use `WithOptions` to modify `DefaultOptions()` in one place, or tune individual limits with `WithMaxFileSize`, `WithMaxFiles`, `WithMaxTotalSize` and `WithMaxExtractPathDepth`.
- At most 1 MiB of padding is allowed after the tar end marker, and appended gzip members are ignored. The zip central directory is parsed before quota checks, so a very large zip can still consume memory.
- For safety, extraction does not restore ownership, timestamps or setuid/setgid bits from the archive; only plain permission bits are applied.
- `WithExcludePatterns`, `WithIncludeOnly` and `WithAllowedExtensions` apply to both compression and extraction; a pattern without `/` matches the entry basename, otherwise it matches the full relative path.
- Archive files are created with mode `0600`, extracted files `0600`, directories `0750`; `WithPreserveExecutable(true)` keeps the executable bit, and `WithArchiveFileMode` / `WithExtractFileMode` / `WithExtractDirMode` override the defaults.

### fileutils

```go
import (
	"context"

	"github.com/keron-8620/go-pkg/fileutils"
)

ctx := context.Background()
err := fileutils.CopyFile(ctx, "src.bin", "dst.bin") // same-directory temp file + atomic rename
err = fileutils.Move(ctx, "old.bin", "new.bin")      // falls back to copy + delete across filesystems
err = fileutils.SafeRemoveAll(ctx, "tmp")            // supports context cancellation
err = fileutils.MkdirAll(ctx, "data/cache", 0o755)   // create directories recursively
```

Behavior and security constraints:

- Supported platforms: Linux, macOS and BSD-like systems; Windows, plan9 and other non-Unix platforms have no implementation and cannot compile this package.
- `CopyFile` / `WriteReaderToFile` use a same-directory temp file + atomic `rename`, preserving the source mode and mtime; `WriteReaderToFile(..., overwrite=false)` uses a hard link so a concurrently created file is never overwritten.
- `CopyDir` / `SyncNewFiles` preserve only content, permission bits and mtime; ownership, ACLs, xattrs, setuid/setgid bits, hard links and sparse files are not preserved.
- `Move` only falls back to copy + delete on a genuine cross-device error; temporary paths are unique. If the destination is written but deleting the source fails, the returned error states that the target was written.
- `CopyDir` rejects a symlink source directory; symlinks inside the tree are copied as links. A destination inside the source returns `ErrDestinationInsideSource`.
- Private-key I/O rejects symlinks, checks ownership/mode and replaces atomically; only directories created by the call are tightened.
- `ValidatePath` rejects only genuine relative escapes (cleaned path is `..` or starts with `../`); `a/../b` is valid.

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

### serializer

```go
import "github.com/keron-8620/go-pkg/serializer"

result, err := serializer.WriteJSON("config.json", cfg,
	serializer.WithAtomic(true),
	serializer.WithIndent(2),
)
if err != nil {
	log.Fatal(err)
}
_ = result // {FilePath, Size, Duration, Success, Error}; never nil, even on failure

var loaded map[string]any
if _, err := serializer.ReadJSON("config.json", &loaded, serializer.WithMaxFileSize(1<<20)); err != nil {
	if errors.Is(err, fs.ErrNotExist) {
		// the error chain preserves fs.ErrNotExist / fs.ErrPermission / context.Canceled
	}
}

yamlBytes, _, err := serializer.MarshalYAML(map[string]any{"name": "demo"})
_ = yamlBytes
_ = err
```

Behavior and security constraints:

- `WithAtomic(true)` uses a unique temp file in the target directory + `fsync` + `rename`, cleaning up on failure; concurrent writes to the same path cannot corrupt each other through a shared temp name, and overwriting preserves the existing mode.
- Writes are fully encoded in memory and checked against `WithMaxFileSize` before the destination is opened, so encoding failures or size overruns never truncate the original file. Non-atomic writes may still leave partial content on a disk failure.
- Reads `Stat` first and then cap actual reads with `io.LimitReader` to reduce TOCTOU; empty or whitespace-only files return an error.
- If the destination is a symlink, both atomic and non-atomic writes follow it to the final target and leave the link itself untouched; dangling links return an error.
- Paths may be relative or absolute; only empty paths, whitespace-only paths and NUL bytes are rejected. The package is not a sandbox and does not sanitize traversal, so untrusted paths must be validated by the caller.
- `WithTimeout(0)` is the default (no extra timeout); cancellation via `WithContext` is cooperative and checked before each file read/write.
- Defaults: `FileMode=0644`, `DirMode=0755`, `Indent=0`, `Atomic=false`, `MaxFileSize=0`, `EscapeHTML=true`; `DefaultOptions()` returns a safely mutable copy that can be passed as a group with `WithOptions`.
- `Result.Duration` is a nanosecond integer in JSON and a goccy-encoded readable string (for example `1ms`) in YAML.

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

