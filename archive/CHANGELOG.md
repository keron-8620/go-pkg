# Changelog

All notable changes to the `archive` module are documented in this file. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
module adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
(with `archive/vX.Y.Z` tags, as required by Go modules in a multi-module
repository).

## Unreleased

### Fixed

- `UntarGz` / `ValidateSingleDirTarGz` now count every tar header, including
  pax global headers (`TypeXGlobalHeader`), against `WithMaxFiles`. A crafted
  archive with hundreds of thousands of pax headers could previously bypass the
  entry limit and consume CPU/memory proportional to the header count.
- `ValidateSingleDirZip` / `ValidateSingleDirTarGz` open the source with a
  non-blocking descriptor and reject non-regular files. A FIFO passed as the
  source used to block the validation call forever (`os.Open` on a FIFO).
- `Unzip` / `Untar*` reject a destination that is, or contains, the process
  working directory. Previously the commit step could rename the cwd out from
  under the process (for example `Unzip(zip, ".")`), leaving relative paths
  broken while reporting success.
- Directory creation no longer re-applies `chmod` after losing an `os.Mkdir`
  race with `os.ErrExist`; the `chmod` only runs for directories created by the
  current call, closing a TOCTOU window that could widen permissions of a
  directory swapped in by another process.
- `CleanupStaging` now works on Solaris/AIX: `lockStagingMarker` opened the
  marker `O_RDONLY` while the record-lock backend takes `F_WRLCK`, which POSIX
  rejects with `EBADF`. The marker is opened `O_RDWR` so creation and cleanup
  use the same lock direction.
- Extraction cleanup removes the staging directory before its marker and skips
  marker removal when `RemoveAll` fails. Previously a failed `RemoveAll` left a
  `.extract-*` directory without a marker, invisible to `CleanupStaging`, so it
  could never be reclaimed.
- `commitDir` writes the backup marker before renaming the destination away
  (and refreshes it right after committing). A crash between the rename and the
  marker write used to leave an orphan `.archive-backup-*` directory that no
  cleanup path could recognize.
- `Unzip` / `ValidateSingleDirZip` reject bytes after the zip end-of-central-
  directory record with `ErrTrailingData` instead of silently accepting them,
  matching the existing `tar.gz` behavior. Legitimate EOCD comments are still
  accepted.
- The zip central directory must now end exactly at the EOCD record (and the
  zip64 EOCD record must be adjacent to its locator). `archive/zip` accepts
  SFX prefixes and intervening data through `baseOffset`, so a valid zip with
  arbitrary bytes prepended or inserted was previously treated as a legitimate
  archive. Such inputs now fail with `ErrUnsupportedFormat`.
- Orphan staging markers are only removed once their mtime is older than the
  cleanup grace period. `commitDir` pre-writes the backup marker before the
  rename, so a concurrent `CleanupStaging` could otherwise delete a marker the
  commit was about to rely on.
- Concurrent extractions into the same destination no longer corrupt each
  other. In-process commits are serialized per canonical destination path, and
  `commitDirWith` records the committed tree's identity: if the destination was
  replaced by another extraction, the rollback keeps the backup (with its
  `StagingBackup` marker) and returns `ErrDestinationConflict` instead of
  deleting the winner's tree. Previously the loser's rollback could `RemoveAll`
  a directory that had already been committed successfully by the winner.
- Hardlink resolution is now linear instead of O(N²): pending links are resolved
  by walking the target chain once (with cycle detection and reverse-order
  creation), and a cyclic chain reports `ErrMissingHardlinkTarget` with the
  chain. Chains of thousands of links no longer take tens of seconds.
- Hardlinks now validate the symlink parents of the link's own path, not only
  those of its target, so a directory symlink cannot redirect the link outside
  the extraction root.
- `tar.gz` extraction rejects non-zero bytes after the tar end marker with
  `ErrTrailingData` (zero padding up to 1 MiB remains accepted), matching the
  strict zip trailer handling instead of silently tolerating a second stream.
