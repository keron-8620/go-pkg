# Changelog

All notable changes to the `db` module are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the module
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html) (with
`db/vX.Y.Z` tags, as required by Go modules in a multi-module repository).

## [Unreleased]

### Added

- `NewDBContext` / `CloseDB`: validate `DBConf`, create the `sqlx` pool
  and fail fast with `PingContext`; pool parameters (idle/open connections,
  connection lifetime and idle time) use documented defaults when zero and no
  limit when negative. `DBConf.ConnectTimeout` (default 5s) bounds the startup
  ping so a dead database cannot block on `context.Background()`.
- `RunDBOp` / `OpRead` / `OpWrite` / `OpList`: unified per-operation timeouts,
  latency measurement, slow-query warnings and `slog` error logging. Client list
  validation failures (`ErrInvalidListOption`) are logged at WARN instead of
  ERROR, `DBOpKind.Valid` exposes the declared operation kinds, and unknown
  kinds are rejected instead of silently using the read configuration.
- `DBErrorMapper`, `Registry` and `DBRegistry`: database-driver/ORM error to
  `errorx` business-code mapping. The mapping order is: existing `*errorx.Error`,
  custom mapper, `BizCoder`/`ErrorCoder`, `context.Canceled`/
  `DeadlineExceeded`, `database/sql` sentinels, ORM text matches, driver-native
  text, and finally `CodeDBError`.
- `FromDBError`, `MapError`, and `Is*` helpers for the common database errors
  (record not found, duplicated key, foreign key, check constraint, missing
  WHERE clause, invalid transaction, and the other ORM misuse errors migrated
  from `errorx`).
- `ListOptions` / `ListFilter` / `ListFilterField`: shared pagination,
  filtering and ordering input for repository list queries, with
  `ValidateListOptions`, `ValidateListFilters` and `ValidateFilterValue`
  enforcing bounds, field allowlists, operator/type compatibility, the
  `MaxFilterCount` (100) cap, the `MaxOrderTerms` (8) cap and the
  `MaxFilterInValues` (500) cap for `in`/`not in`.
- `ValidateFilterValue` rejects a filter whose `Field` does not match the
  declared `ListFilterField.Name`, catching direct-helper misuse.
- Numeric filter validation accepts integral `float64`/`float32`/`json.Number`
  values (JSON decoding produces `float64` by default, or `json.Number` with
  `UseNumber`), rejects fractional/NaN/Inf values, and enforces int64/uint64
  overflow boundaries.
- `ValidateListOrder`: validates a comma-separated `ORDER BY` clause against the
  same `[]ListFilterField` allowlist; only declared fields plus `asc`/`desc` are
  accepted, so the validated string cannot contain injected SQL.
- `ErrInvalidListOption` is mapped to `errorx.CodeInvalidParam` (HTTP 400) by a
  built-in `Registry` mapper, so client-side list validation failures no longer
  fall through to `CodeDBError` (HTTP 500). User mappers still run first.
- `MapError` / `FromDBError` keep the captured stack top at the caller of the
  exported mapping function instead of exposing `db`/`errorx` internal frames.
- Documentation for the runtime dependency contract: standard library, `errorx`
  and `github.com/jmoiron/sqlx`; no other ORM or driver is pulled in.
- Optional integration tests (`-tags integration`) run against a real embedded
  SQLite driver (`modernc.org/sqlite`, test-only dependency) and cover real
  connect/query plus unique/check-constraint error mapping.

### Changed

- **Breaking:** `NewDBContext` now returns `*sqlx.DB` instead of `*sql.DB` and
  `CloseDB` takes `*sqlx.DB` instead of `*sql.DB`; connections are opened with
  `sqlx.Open`. The database/sql driver name, DSN and pool semantics are
  unchanged. `*sqlx.DB` embeds `*sql.DB` but is not assignable to it; callers
  holding a `*sql.DB` variable or passing it to an API expecting `*sql.DB`
  should switch to `*sqlx.DB` or pass `.DB`.
- Added `github.com/jmoiron/sqlx v1.4.0` as a runtime dependency.

### Notes

- `db/go.mod` now requires `errorx v0.5.0`. Because `errorx/v0.5.0` is not yet
  tagged, a development-only `replace .../errorx => ../errorx` is kept; publish
  `errorx/v0.5.0` first, then remove the replace, run `go mod tidy`, and tag
  `db/v0.1.0`.
