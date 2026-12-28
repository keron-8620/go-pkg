// Package db provides database helpers on top of sqlx (database/sql): connection
// pool creation, unified operation wrapping (timeouts, slow-query warnings and
// structured error logging), and mapping of driver/ORM errors to errorx business
// codes.
//
// The module depends on the standard library, errorx and github.com/jmoiron/sqlx
// at runtime; drivers are selected by the caller through blank imports.
//
// Client-facing list input is validated by ValidateListOptions, ValidateListFilters
// and ValidateListOrder. Errors wrapping ErrInvalidListOption are classified as
// errorx.CodeInvalidParam (HTTP 400) by MapError and RunDBOp.
package db
