# serializer

JSON/YAML serialization plus file I/O helpers.

Module path:

```text
github.com/keron-8620/go-pkg/serializer
```

Package name: `serializer`.

```go
import "github.com/keron-8620/go-pkg/serializer"
```

English is the documentation language here; public error messages are English. Use the exported sentinel errors with `errors.Is` instead of matching
message text.

## API overview

| Function | Description |
| --- | --- |
| `ReadJSON(path, v, opts...)` / `ReadYAML(...)` | Read and decode a file; returns the known byte count and `error`. `Read*WithTimeout(path, v, timeout, opts...)` adds a timeout. |
| `WriteJSON(path, data, opts...)` / `WriteYAML(...)` | Encode and write a file; returns the written byte count and `error`. Non-atomic by default; `WithAtomic(true)` enables atomic replacement. |
| `MarshalJSON(data, opts...)` / `MarshalYAML(...)` | In-memory encode; returns `[]byte` and `error`. |
| `UnmarshalJSON(data, v, opts...)` / `UnmarshalYAML(...)` | In-memory decode; returns only `error`. |

## Options

| Option | Default | Description |
| --- | --- | --- |
| `WithAtomic(bool)` | `false` | Write to a unique temp file in the target directory, `fsync`, then `rename`. Concurrent writers to one path are safe. On Unix it can replace a read-only target; on Windows replacing a read-only target fails. |
| `WithMaxFileSize(int64)` | `0` (unlimited) | File size limit for reads/writes. Reads use `io.LimitReader` against TOCTOU growth; writes check the encoded size before opening the target. |
| `WithMaxYAMLExpansion(int)` | `1000000` | Upper bound on the estimated YAML anchor/alias expansion node count. Exceeding it returns `ErrYAMLExpansionTooLarge`. The estimate is approximate and is not an exact decoded size. |
| `WithMaxYAMLExpansionBytes(int64)` | `8388608` (8 MiB) | Upper bound on cumulative scalar bytes produced by alias expansion, preventing a few aliases over a huge scalar from amplifying memory. Documents without aliases are unaffected. |
| `WithTimeout(time.Duration)` | `0` (none) | Derives a context with a deadline. Cancellation is cooperative; `0`/negative means no extra timeout. |
| `WithContext(ctx)` | `context.Background()` | Cooperative cancellation. |
| `WithFileMode(os.FileMode)` | `0644` | Mode for new files (applied exactly by atomic writes, ignoring umask). On Unix, atomic replacement of an existing file preserves only its plain permission bits; setuid/setgid/sticky are dropped. |
| `WithDirMode(os.FileMode)` | `0755` | Mode for created parent directories. |
| `WithIndent(int)` | `0` | Indent width for JSON, also used for YAML (spaces only). `0` keeps the format default. |
| `WithIndentString(string)` | `""` | Custom indent string. JSON accepts `"\t"` and arbitrary strings; YAML only accepts spaces and returns `ErrUnsupportedIndent` otherwise. |
| `WithEscapeHTML(bool)` | `true` | Whether JSON escapes `<`, `>`, and `&`. |
| `WithOptions(SerializerOptions)` | - | Replaces the whole configuration. Zero `FileMode`/`DirMode` fall back to defaults, nil `Context` becomes `context.Background()`, negative `Indent`/`MaxFileSize`/`Timeout` are normalized to zero, and `MaxYAMLExpansion`/`MaxYAMLExpansionBytes<=0` fall back to defaults. Note that `EscapeHTML`'s zero value is `false`; set `EscapeHTML: true` explicitly to keep the default escaping. Later options still override fields. |

`DefaultOptions()` returns a copy of the defaults. A `SerializerOption` is
reusable across calls.

## Behavior and constraints

- Paths may be relative or absolute. The package rejects empty paths, paths that
  are only whitespace, and paths containing NUL bytes. It is not a sandbox and
  performs no path-traversal protection: treat paths as trusted input.
- When the target does not exist the parent directory is created automatically.
  Lexical `.`/`..` components are normalized only when that does not change how
  the OS resolves the path; a `..` preceded by a symlink is left untouched and
  resolved by the OS.
- `WithAtomic(true)` on Unix preserves existing plain permission bits
  (setuid/setgid/sticky are dropped). The temp file stays `0600` until the write succeeds and
  `chmod` runs, then it is `fsync`ed and renamed. Rename creates a new inode:
  owner/group become the current process user/group, ACLs/xattrs are not
  preserved, and existing hard links keep pointing at the old inode. On Unix the
  write needs only parent-directory permission and can replace a read-only
  target. Windows `MoveFileEx` cannot replace a read-only target, and Unix
  special bits have no Windows equivalent; directory `fsync` is a no-op there.
  If the directory `fsync` fails after the rename has committed, the write
  returns `int64(len(data))` together with the error: the target may already
  contain the new data and the error only means the directory entry is not
  confirmed durable. Failed writes clean up the temp file.
- Non-atomic writes (the default) encode the whole value into memory first.
  Existing targets are opened `O_WRONLY` without truncation; only
  known-nonexistent targets use `O_CREATE|O_EXCL`. After opening, the code
  rechecks the context and that the file is regular, and truncates to the actual
  written length only after a successful write. Cancellation before the first
  chunk leaves an existing file untouched; a file created by this call is
  removed on a best-effort basis. After writing starts, cancellation/failure
  truncates to the written length when possible, but a failed truncation may
  leave mixed old/new bytes. Non-atomic writes do not call `fsync`; a successful
  return does not guarantee durability. Use `WithAtomic(true)` when durability
  or consistency matters.
- Symlink targets are followed for both atomic and non-atomic writes; the link
  itself is preserved. Dangling links return an error. This intentionally
  differs from the sibling `fileutils` module, whose `CopyFile`,
  `WriteReaderToFile`, and `Move` replace the destination link itself; be aware
  of the difference when mixing the two modules.
- Reads `Stat` first to reject directories, FIFOs, devices, and other
  non-regular files (`ErrNonRegularFile`) and to pre-check the size limit, then
  caps the actual read with `io.LimitReader`. Writes never read the target size
  (it may not exist); they check the encoded length in memory before opening
  the target. A missing target whose path ends with a path separator returns
  `ErrInvalidPath` without creating parent directories first. On Unix, reads
  and non-atomic writes also open with `O_NONBLOCK` and recheck with
  `file.Stat`, so replacing the path with a FIFO between `Stat` and `Open`
  cannot block the call. Other platforms retain a small race window.
- Decoding JSON numbers into `interface{}` uses `float64`, so integers beyond
  2^53 lose precision. Use `json.Decoder.UseNumber`, `json.Number`, or a
  concrete typed field when exact integers matter; this package does not change
  the behavior.
- A UTF-8 BOM is left to the underlying libraries: JSON fails to decode, while
  YAML does not error but treats the BOM as part of the first key (for example
  `\ufeffkey`), so looking up `key` fails. This package does not strip BOMs.
- Every returned error supports `errors.Is` for the underlying cause
  (`fs.ErrNotExist`, `fs.ErrPermission`, `context.Canceled`,
  `context.DeadlineExceeded`); a missing file keeps the original
  `*fs.PathError` in the chain.
- Sentinel errors: `ErrEmptyFile`, `ErrEmptyData`, `ErrFileTooLarge`,
  `ErrInvalidPath`, `ErrInvalidReceiver`, `ErrNonRegularFile`,
  `ErrMultipleDocuments`, `ErrYAMLExpansionTooLarge`, `ErrUnsupportedIndent`.
  Classify with `errors.Is`, not message text.
- There is no strict mode (`strict`/`DisallowUnknownFields`): both JSON and
  YAML ignore fields that are absent from the target type. Implement strict
  validation yourself or use the underlying libraries directly.
- Nesting depth has no package-level cap: `encoding/json` and goccy each carry
  their own depth protection (about 10000 levels and goccy
  `ErrExceededMaxDepth`), returning an error instead of overflowing the stack.
  Malicious deeply nested input still costs memory and CPU proportional to its
  depth.
- Document splitting relies on goccy lexer document-header tokens. A `---`
  whose `-` characters sit at column 0 inside a multi-line double-quoted scalar
  is treated as a document separator and fails to parse. That is an existing
  goccy limitation (goccy alone cannot parse such input either); rewrite the
  input if it must be supported.
- `Read/Write*WithTimeout(path, ..., timeout, opts...)`: `timeout<=0` means no
  extra timeout, and `timeout>0` appends the timeout option last so it wins over
  `WithTimeout` in `opts`. After decoding, after truncation for non-atomic
  writes, and before rename for atomic writes, the context is checked again.
  Calls past the deadline return a timeout when possible, but expiry after
  those checkpoints (rename/sync/close) may still succeed.
- YAML input must contain exactly one document. More than one non-empty data
  document returns `ErrMultipleDocuments`; trailing empty documents are
  ignored. Comment-only input, a lone `---`, or a lone `...` returns
  `ErrEmptyFile`/`ErrEmptyData`. The goccy parser drops data documents that
  follow an empty document, so this package splits input at document headers
  and parses each segment instead of silently losing data. `%YAML`/`%TAG`
  directives stay attached to the following document, and syntax errors report
  original-file line numbers.
- YAML anchors/aliases are estimated from the AST and rejected once the
  expansion exceeds `MaxYAMLExpansion` (default 1,000,000) nodes or
  `MaxYAMLExpansionBytes` (default 8 MiB) of alias-expanded scalar bytes, with
  `ErrYAMLExpansionTooLarge`. Documents without aliases are unaffected. When an
  anchor name is redefined, an alias resolves to the nearest preceding
  definition, so a trailing redefinition cannot bypass the limit. The estimate
  is approximate and is not an exact decoded size; untrusted input should still
  be size-limited.
- YAML indentation uses goccy's
  `MarshalWithOptions(yaml.Indent(n))` and supports spaces only. A non-space
  `IndentString` returns `ErrUnsupportedIndent`.
- This package has no streaming Encoder/Decoder: reads and writes materialize
  the whole value in memory. Use `encoding/json` or `goccy/go-yaml` directly
  for streaming or very large files.
- Concurrent writes to one path should use `WithAtomic(true)`: the last rename
  wins and every read observes one complete write.

## Example

```go
package main

import (
	"errors"
	"io/fs"
	"log"

	"github.com/keron-8620/go-pkg/serializer"
)

func main() {
	path := "config.json"

	written, err := serializer.WriteJSON(path, map[string]any{
		"name": "demo",
		"port": 8080,
	}, serializer.WithAtomic(true), serializer.WithIndent(2))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("written=%d bytes", written)

	var cfg map[string]any
	if _, err := serializer.ReadJSON(path, &cfg, serializer.WithMaxFileSize(1<<20)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			log.Fatal("config file not found")
		}
		log.Fatal(err)
	}
}
```

## Testing

```bash
cd serializer
go test -race ./...
go test -cover ./...
```
