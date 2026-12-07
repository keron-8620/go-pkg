# Changelog

All notable changes to the `serializer` module are documented in this file. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
module adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
(with `serializer/vX.Y.Z` tags, as required by Go modules in a multi-module
repository).

## Unreleased

### Changed

- Atomic writes now preserve only the existing file's plain permission bits
  (`os.ModePerm`). `setuid`/`setgid`/`sticky` are dropped: `rename` creates a
  new inode whose content is fully replaced, so carrying privileged bits over
  silently has no sound meaning. This matches `fileutils.CopyFile`.
- `writeFileAtomic` now returns an error when syncing the parent directory after
  `rename` fails, instead of hiding it. `EINVAL` from filesystems that do not
  support directory fsync is treated as success (matching `fileutils`), so a
  committed rename is not reported as a failure there. Callers can still
  distinguish "written but not durably committed" on other sync errors. On
  Windows directory sync remains a no-op.

### Fixed

- Genuine directory-sync failures during atomic writes are no longer discarded,
  so a successful return means the rename was actually flushed where the platform
  supports it; only unsupported-directory-fsync `EINVAL` is ignored.
- When the parent-directory sync fails after the `rename` has already committed,
  `Write` now returns the number of bytes written together with the error instead
  of `0`. The file content may already be visible, so the error means "committed
  but directory entry not confirmed durable", not "nothing was written".
