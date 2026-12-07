# Changelog

All notable changes to the `db` module are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the module
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html) (with
`db/vX.Y.Z` tags, as required by Go modules in a multi-module repository).

## [Unreleased]

### Added

- `NewDBContext` / `CloseDB`: validate `DBConf`, create the `database/sql` pool
  and fail fast with `PingContext`; pool parameters (idle/open connections,
  connection lifetime and idle time) use documented defaults when zero and no
  limit when negative.
- `RunDBOp` / `OpRead` / `OpWrite` / `OpList`: unified per-operation timeouts,
  latency measurement, slow-query warnings and `slog` error logging.
- `DBErrorMapper`, `Registry` and `DBRegistry`: database-driver/ORM error to
  `errorx` business-code mapping. The mapping order is: existing `*errorx.Error`,
  custom mapper, `BizCoder`/`ErrorCoder`, `context.Canceled`/
  `DeadlineExceeded`, `database/sql` sentinels, ORM text matches, driver-native
  text, and finally `CodeDBError`.
- `FromDBError`, `MapError`, and `Is*` helpers for the common database errors
  (record not found, duplicated key, foreign key, check constraint, missing
  WHERE clause, invalid transaction, and the other ORM misuse errors migrated
  from `errorx`).
- Documentation for the runtime dependency contract: standard library and
  `errorx` only; no ORM or driver is pulled in.

### Notes

- This module has not been tagged yet. Its `go.mod` currently requires
  `errorx v0.4.0`, which also has not been released; the development-only
  `replace .../errorx => ../errorx` directive must be removed (and
  `errorx/v0.4.0` tagged first) before publishing `db/v0.1.0`.
