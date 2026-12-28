//go:build integration

// Integration tests against a real database driver. They are opt-in because
// they need a driver dependency and a writable database:
//
//	go test -tags integration ./db/...
//
// The tests use an embedded SQLite database (modernc.org/sqlite), so no server
// or DSN environment variable is required. The build tag keeps the driver out of
// the default dependency graph.

package db_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/keron-8620/go-pkg/db"
	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func openSQLite(t *testing.T) *sqlx.DB {
	t.Helper()

	pool, err := db.NewDBContext(context.Background(), &db.DBConf{
		Type:           "sqlite",
		Dsn:            filepath.Join(t.TempDir(), "integration.db"),
		MaxOpenConns:   1,
		ConnectTimeout: 5 * time.Second,
	})
	require.NoError(t, err)
	require.NotNil(t, pool)

	t.Cleanup(func() {
		_ = db.CloseDB(pool)
	})
	return pool
}

func TestSQLiteIntegrationListAndErrorMapping(t *testing.T) {
	pool := openSQLite(t)
	ctx := context.Background()

	_, err := pool.ExecContext(ctx, `CREATE TABLE users (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		age INTEGER NOT NULL CHECK (age >= 0)
	)`)
	require.NoError(t, err)

	_, err = pool.ExecContext(ctx, `INSERT INTO users (id, name, age) VALUES (1, 'alice', 30)`)
	require.NoError(t, err)

	var name string
	err = db.RunDBOp(ctx, nil, nil, nil, db.OpRead, "get user", func(ctx context.Context) error {
		return pool.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, 1).Scan(&name)
	})
	require.NoError(t, err)
	assert.Equal(t, "alice", name)

	// A missing row must map to the not-found business code, not CodeDBError.
	err = db.RunDBOp(ctx, nil, nil, nil, db.OpRead, "get missing user", func(ctx context.Context) error {
		var missing string
		return pool.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, 999).Scan(&missing)
	})
	require.Error(t, err)
	e, ok := errorx.FromError(db.MapError(err))
	require.True(t, ok)
	assert.Equal(t, errorx.CodeResourceNotFound, e.Code())

	// A unique violation must map to the duplicate-key business code.
	err = db.RunDBOp(ctx, nil, nil, nil, db.OpWrite, "insert duplicate user", func(ctx context.Context) error {
		_, execErr := pool.ExecContext(ctx, `INSERT INTO users (id, name, age) VALUES (2, 'alice', 20)`)
		return execErr
	})
	require.Error(t, err)
	e, ok = errorx.FromError(db.MapError(err))
	require.True(t, ok)
	assert.Equal(t, errorx.CodeDuplicatedKey, e.Code())

	// A check violation must map to the check-constraint business code.
	err = db.RunDBOp(ctx, nil, nil, nil, db.OpWrite, "insert invalid age", func(ctx context.Context) error {
		_, execErr := pool.ExecContext(ctx, `INSERT INTO users (id, name, age) VALUES (3, 'bob', -1)`)
		return execErr
	})
	require.Error(t, err)
	e, ok = errorx.FromError(db.MapError(err))
	require.True(t, ok)
	assert.Equal(t, errorx.CodeCheckConstraintViolated, e.Code())

	// List validation failures surface as HTTP 400 through RunDBOp.
	err = db.RunDBOp(ctx, nil, nil, nil, db.OpList, "list users", func(context.Context) error {
		return db.ErrInvalidListOption
	})
	require.Error(t, err)
	e, ok = errorx.FromError(db.MapError(err))
	require.True(t, ok)
	assert.Equal(t, errorx.CodeInvalidParam, e.Code())
	assert.Equal(t, 400, e.HTTPStatus())
}
