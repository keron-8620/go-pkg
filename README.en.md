# go-pkg

A general-purpose Go library, organized as a multi-module repository with several independently importable modules, including `archive`, `cryptoutil`, `db`, `errorx`, `fileutils`, `remote` and `serializer`.

## Modules

| Module | Import path | Description |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | Secure archiving: zip and tar.gz compression/extraction, single-top-level-directory validation, path traversal and symlink protections, atomic commits, entry/size/path-depth quotas, include/exclude filters |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | Cryptography and security utilities: AES-GCM, XChaCha20-Poly1305, Argon2id, bcrypt, scrypt, HKDF, HMAC, SHA-256/512, RSA/ECDSA asymmetric encryption and signing, key generation, random password generation, streaming file encryption |
| `db` | `github.com/keron-8620/go-pkg/db` | Database helpers on top of `sqlx` (`database/sql`): connection pool creation, timeout/slow-query/logging wrapper, database error mapping and validated pagination/filter/order input for list queries; see [db/README.md](db/README.md) |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | Structured business error codes and error handling: code ranges and HTTP status mapping, error wrapping with stack traces, web response rendering and panic recovery; see [errorx/README.md](errorx/README.md) |
| `fileutils` | `github.com/keron-8620/go-pkg/fileutils` | File and directory utilities: copy, move, remove, mkdir, atomic writes, secure private-key I/O, path validation and recursive listing; see [fileutils/README.md](fileutils/README.md) |
| `remote` | `github.com/keron-8620/go-pkg/remote` | SSH/WinRM transport: credential resolution, host-key verification, single-command execution and WinRM client construction; see [remote/README.md](remote/README.md) |
| `serializer` | `github.com/keron-8620/go-pkg/serializer` | JSON/YAML serialization and file I/O: functional options, atomic writes, size limits, cooperative cancellation, symlink and permission handling; see [serializer/README.md](serializer/README.md) |

## Repository layout

```
go-pkg/
├── archive/            # secure archiving module
├── cryptoutil/         # cryptography and security module
├── db/                 # database access, operation wrapping and error mapping module
├── errorx/             # business error codes and error handling module
├── fileutils/          # file and directory utilities module
├── remote/             # SSH/WinRM transport module
├── serializer/         # JSON/YAML serialization and file I/O module
├── LICENSE             # Apache License 2.0
├── README.md
└── README.en.md
```

## Requirements

- Go `1.24.0` or newer: `errorx` and `serializer` declare `go 1.24.0` (`errorx` benchmarks use `testing.B.Loop`, `serializer` uses 1.24 features such as `testing.B.Loop`); `cryptoutil` declares `go 1.26.0` (due to x/crypto); `archive` and `fileutils` declare `go 1.27.0`, and `db` and `remote` declare `go 1.27.4`; `remote` builds on Unix and Windows, while other platforms report unsupported private-key/agent operations.
- Static analysis tools must be built with Go 1.27: `golangci-lint` 2.15.0 and similar binaries built with older Go versions cannot load this repository (they fail with `package requires newer Go version`). Use a lint toolchain matching the Go version, or rely on `go vet`.

## Installation

Every module declares its full import path `github.com/keron-8620/go-pkg/<module>`. See [RELEASING.md](RELEASING.md) for release status: `cryptoutil v0.1.0` and `fileutils v0.1.0` are tagged and available via `go get`; `errorx v0.5.0` is awaiting its tag; `archive`, `db`, `remote` and `serializer` are not released yet, and the `cryptoutil` `v0.1.1`/`v0.1.2` tags have not been pushed to the remote. Modules that are not released yet require a `replace` directive pointing at a local clone (or a `go.work` workspace).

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
	"github.com/keron-8620/go-pkg/db"
	"github.com/keron-8620/go-pkg/errorx"
)

var reg = errorx.NewRegistry(errorx.Options{})

func loadUser(id string) error {
	if id == "" {
		return reg.New(errorx.CodeMissingParam, "user id is required")
	}
	row, err := queryUser(id)
	if err != nil {
		// sql.ErrNoRows, driver text patterns, etc. are mapped uniformly
		return db.MapError(err)
	}
	_ = row
	return nil
}

// Write a uniform JSON response from a web framework context.
// 5xx errors are logged automatically (disable with reg.SetAutoLog(false)).
func handle(c ResponseContext) {
	if err := loadUser("u-1"); err != nil {
		reg.RespondWithError(c, err) // {"code":1000041,"msg":"请求的资源不存在"}
	}
}
```

### archive

```go
import "github.com/keron-8620/go-pkg/archive"

err := archive.Zip("dist", "dist.zip")                              // compress a directory into a zip
err = archive.TarGz("dist", "dist.tar.gz")                          // compress a directory into a tar.gz
err = archive.Unzip("dist.zip", "out")                              // extract; existing destinations are rolled back on normal failures
top, err := archive.ValidateSingleDirZip("dist.zip")                // validate a single top-level directory
```

Behavior and security constraints:

- Extraction first writes every entry into a temporary directory next to the destination. If the destination does not exist it is renamed into place; if it exists, it is first backed up and any entries not overwritten by the archive are merged back after a successful commit. Normal failures roll the destination back to its original state; if the rollback itself fails, the old contents are preserved in a backup directory and the destination may be partially merged, with the backup path included in the error.
- On commit, archive contents win: a directory in the archive replaces an existing file of the same name, and only an existing directory clashing with an archive file returns `ErrDestinationConflict`. Rollback covers in-process errors only: no fsync is performed, so crashes and power loss are outside the atomicity guarantee. Backup cleanup after commit is best-effort and may leave a `.archive-backup-*` directory; if rollback of the merge itself fails, the backup is preserved and its path is included in the error.
- Absolute paths, any `..` segment (including forms such as `a/../b` that stay inside the root after cleaning), Windows drive prefixes and NUL bytes are rejected; non-directory entries that resolve to the archive root (for example a regular file named `.`) return `ErrInvalidPath`, while the tar root directory entry is skipped.  Parent directories are `Lstat`-checked segment by segment and the final file is opened with `O_NOFOLLOW`, so pre-existing symlinks cannot redirect writes outside the extraction root (a TOCTOU window remains between check and open; the destination should only be writable by trusted processes).
- Distinct raw entry names that normalize to the same path (backslash/slash mixes, `./a` versus `a`, etc.) return `ErrDestinationConflict` during extraction and `ValidateSingleDir`; repeated entries with the same raw name overwrite in archive order, matching tar semantics.
- Symlinks are preserved by default after validating that their targets stay inside the extraction root (backslashes in targets are validated as separators and normalized when the link is created); use `WithSymlinks(archive.SymlinkSkip)` to skip them or `archive.SymlinkError` to reject them. Compression can reject links escaping the archive with `WithRejectEscapingSymlinks(true)`. Hardlinks are created immediately when the target already exists, so later replacements of the target do not change the established link; links whose target appears later are resolved after all entries, so tarballs that reference a target appearing later are supported. A missing target (or one skipped by filters) returns `ErrMissingHardlinkTarget` and fails the whole extraction; a target that exists but is not a regular file (directory, symlink, etc.) returns `ErrUnsupportedEntryType`. FIFOs, device nodes and other unsupported entries also return `ErrUnsupportedEntryType`.
- Defaults: a 2s lease heartbeat (tune with `WithStagingLeaseHeartbeat`; 0 means default), 100 MiB per file, 10000 entries (directories, links and the tar root entry included), 1 GiB total extracted size (compression also counts the regular-file bytes written and returns `ErrTotalSizeExceeded`), path depth 100. Structural validation honours the same entry-count, per-file, total-size and context limits. During extraction, size quotas count the declared sizes of the regular entries that are actually read: zip entries skipped by filters are not decompressed and therefore not counted, while tar.gz still reads skipped entries to reach later ones, so they must be counted — otherwise filters would become a way around the limits. Structural validation reads every entry and counts all regular entries. Extraction also bounds the total by the bytes actually written while copying, so forged declared sizes cannot fill the disk before the size check trips. A zero value means unlimited; use `WithOptions` to modify `DefaultOptions()` in one place (zero-valued mode fields are filled with the defaults), or tune individual limits with `WithMaxFileSize`, `WithMaxFiles`, `WithMaxTotalSize` and `WithMaxExtractPathDepth`.
- Crashes, forced termination or a failed rollback may leave `.extract-*` / `.archive-backup-*` staging directories; this package writes a sibling `.marker` file when creating them. `archive.StagingDirs(dir)` only returns marked directories and sets `SafeToDelete`: extract staging directories are `true` (only partial output from an interrupted extraction), while commit backups are `false` (they may hold the only copy of the old destination). `SafeToDelete` means deleting loses no user data; it does not mean the directory is currently unused — a live extraction directory is also `true`, so clean up through `CleanupStaging` instead of deleting it directly. `archive.CleanupStaging(dir)` removes only directories judged safe; backups are kept for manual review. Markers are opened with O_NOFOLLOW and size-checked; extraction holds an exclusive lock on the marker and `CleanupStaging` skips in-use staging directories: flock on Linux/macOS/BSD, LockFileEx on Windows and POSIX record locks on Solaris/AIX, with an in-process registry covering same-process concurrency. Platforms without any file lock (plan9, js/wasm, etc.) fall back to an mtime lease: extraction refreshes the marker mtime every 2s by default (tune with `WithStagingLeaseHeartbeat`) and `CleanupStaging` only removes directories whose marker has been silent longer than the 15s default grace period (tune with `CleanupStagingWithGrace`); the grace period should be well above the heartbeat interval; only filesystems that expose a lock API but reject locking (some NFS/FUSE mounts) make `CleanupStaging` return `ErrStagingCleanupUnsupported` and delete nothing, avoiding removal of in-use staging directories; when no concurrent compression/extraction is running, `CleanupStagingUnsafe` forces cleanup (extraction itself degrades to no locking there). Orphan markers (without a matching directory, or whose path was replaced by a symlink/regular file) are swept, each staging unit is counted once, a failing directory does not stop the rest, and unmarked staging directories left by older versions are not recognized and must be cleaned manually.
- Compression accepts a directory, a file, or `.` (the top-level name is the resolved directory name); sources without a derivable top-level name (such as `/`) return `ErrInvalidPath`, and entry names containing backslashes return `ErrInvalidPath` by default; `WithAllowBackslashNames(true)` opts in (the extractor still normalizes backslashes to separators, so names may change; intended for archives consumed by external tools; distinct raw names whose normalized paths collide are rejected with `ErrDestinationConflict` instead of silently overwriting, while entries with the same raw name still overwrite in archive order). Replacing an existing archive first renames the old file to a sibling backup instead of deleting it, and rolls back on failure; a backup that cannot be removed returns `ErrBackupLeftover` (the new archive is already committed and old data may remain at the reported path). Extraction sources must be regular files: on Unix they are opened with O_NONBLOCK and then fstat-checked, so directories, FIFOs and similar return `ErrInvalidPath` and a FIFO swapped in after the check cannot block the process.
- At most 1 MiB of padding is allowed after the tar end marker, and appended gzip members are ignored. The zip central directory is parsed before quota checks, so a very large zip can still consume memory.
- Duplicate detection compares entry-name bytes: on case-insensitive or Unicode-normalizing filesystems (such as the default APFS on macOS), entries that differ only by case or normalization form may still land on the same path and overwrite each other.
- The lease used on platforms without file locks depends on the marker mtime and the local clock: large clock skew on a shared filesystem can misjudge liveness, so keep clocks in sync; an extraction paused longer than the grace period can still be removed by a concurrent cleanup.
- For safety, extraction does not restore ownership, timestamps or setuid/setgid bits from the archive; only plain permission bits are applied.
- Supported platforms: Linux, macOS and BSD-like systems; Windows is experimentally supported (CI runs the windows/amd64 tests), and Solaris/AIX compile with fcntl locking.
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
err = fileutils.MkdirAll("data/cache", 0o755)         // create directories recursively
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

encryptor, err := cryptoutil.NewAESFileEncryptor(key)        // AES-GCM streaming file encryption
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
- The package-level `VerifyStringAuto` recognizes PHC, hex, and base64 encodings: unrecognized encodings return an error, while an encoding that decodes to a different digest length than the hasher output returns `(false, nil)`. Password hashers' `HashString`/`VerifyString` handle PHC/bcrypt strings; HMAC/SHA hashers use `HashHex`/`HashBase64` with `VerifyHex`/`VerifyBase64`.

### serializer

```go
import "github.com/keron-8620/go-pkg/serializer"

n, err := serializer.WriteJSON("config.json", cfg,
	serializer.WithAtomic(true),
	serializer.WithIndent(2),
)
if err != nil {
	log.Fatal(err)
}
_ = n // number of bytes written

var loaded map[string]any
if _, err := serializer.ReadJSON("config.json", &loaded, serializer.WithMaxFileSize(1<<20)); err != nil {
	if errors.Is(err, fs.ErrNotExist) {
		// the error chain preserves fs.ErrNotExist / fs.ErrPermission / context.Canceled
	}
}

yamlBytes, err := serializer.MarshalYAML(map[string]any{"name": "demo"})
_ = yamlBytes
_ = err
```

Behavior and security constraints:

- `WithAtomic(true)` uses a unique temp file in the target directory + `fsync` + `rename`, cleaning up on failure; concurrent writes to the same path cannot corrupt each other through a shared temp name, and overwriting preserves the existing plain permission bits (setuid/setgid/sticky are dropped). The temp file stays `0600` until the write completes; rename creates a new inode: the owner and group change to the current process user/group, ACLs/xattrs are dropped, existing hard links still point at the old inode, and only parent-directory permission is needed, so even a read-only target can be replaced; atomic new files bypass umask.
- Non-atomic writes (the default) encode fully in memory and check `WithMaxFileSize` before opening the destination. Existing targets are opened with `O_WRONLY` (no truncation); only a target known to be missing is created with `O_CREATE|O_EXCL`. The context and regular-file status are re-checked before writing, and the file is truncated to the actual length only after a successful write. Encoding failures or size overruns never truncate the original file, and cancellation before the first chunk leaves existing content untouched and removes an empty file created by this call. Cancellation or a write failure after writing starts truncates back to the bytes actually written on a best-effort basis to avoid stale trailing data; if that truncation itself fails, mixed old/new content may remain.
- Reads and writes `Stat` first; reads then cap actual I/O with `io.LimitReader` to reduce TOCTOU. Empty or whitespace-only files return an error, and directories, FIFOs and device files are rejected with `ErrNonRegularFile`. On Unix reads and non-atomic writes open with `O_NONBLOCK` (atomic writes only create a temporary file), so a path replaced by a FIFO between `Stat` and `Open` cannot block, and the handle is re-checked after opening; non-Unix platforms still have a tiny replacement window. Missing files preserve the original `*fs.PathError` in the error chain.
- Business errors are exposed as sentinels: `ErrEmptyFile`, `ErrEmptyData`, `ErrFileTooLarge`, `ErrInvalidPath`, `ErrInvalidReceiver`, `ErrNonRegularFile`, `ErrMultipleDocuments`, all matchable with `errors.Is`.
- If the destination is a symlink, both atomic and non-atomic writes follow it to the final target and leave the link itself untouched; dangling links return an error.
- Paths may be relative or absolute; only empty paths, whitespace-only paths and NUL bytes are rejected. The package is not a sandbox and does not sanitize traversal, so untrusted paths must be validated by the caller.
- `WithTimeout(0)` and `timeout<=0` in `Read/Write*WithTimeout` both mean no extra timeout; cancellation via `WithContext` is cooperative, checked at key boundaries and again after decoding, after truncating a non-atomic write and before closing it, and before the atomic rename. Over-deadline calls try to report a timeout, but expiry after a checkpoint (during rename/sync/close) can still succeed.
- YAML files/inputs must be a single document: multiple non-empty data documents return `ErrMultipleDocuments`, while trailing empty documents are accepted; comments-only, `---`-only or `...`-only inputs return `ErrEmptyFile`/`ErrEmptyData`. The input is parsed into an AST once and the node is reused for decoding, avoiding a second parse. JSON decodes `null` into a map/slice as nil and succeeds, while YAML returns an error when decoding `null` into a mapping target; YAML anchor/alias expansion is not bounded by this package, so untrusted YAML must be size-limited by the caller.
- Defaults: `FileMode=0644`, `DirMode=0755`, `Indent=0`, `Atomic=false`, `MaxFileSize=0`, `EscapeHTML=true`; `DefaultOptions()` returns a safely mutable copy that can be passed as a group with `WithOptions`, which normalizes zero `FileMode`/`DirMode` to the defaults and a nil `Context` to `context.Background()`.

## Concurrency semantics

- `errorx.Registry` guards configuration with an RWMutex and can create errors concurrently; configure it during startup (a single error creation may observe different configuration versions).
- `serializer` atomic writes to the same path are last-`rename`-wins and always complete; non-atomic writes are not concurrency-safe, so callers must serialize them.
- `archive` concurrent extractions into the same destination use unique staging directories, but the commit step replaces the destination, so callers should not extract into the same target concurrently.
- `cryptoutil.AESFileEncryptor` file operations are safe for concurrent use (internal RWMutex); password hashers are stateless; an encryptor is unusable after `Zero`.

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
