package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var fakeDriverSeq atomic.Int64

// fakeDriver is a minimal database/sql driver used to exercise NewDBContext
// without pulling a real database driver into the module.
type fakeDriver struct {
	openErr   error
	pingErr   error
	pingBlock bool
	closeErr  error
}

func (d *fakeDriver) Open(string) (driver.Conn, error) {
	if d.openErr != nil {
		return nil, d.openErr
	}
	return &fakeConn{pingErr: d.pingErr, pingBlock: d.pingBlock, closeErr: d.closeErr}, nil
}

type fakeConn struct {
	pingErr   error
	pingBlock bool
	closeErr  error
}

func (*fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fake driver: prepare is not supported")
}

func (c *fakeConn) Close() error { return c.closeErr }

func (*fakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("fake driver: begin is not supported")
}

func (c *fakeConn) Ping(ctx context.Context) error {
	if c.pingBlock {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.pingErr
}

func registerFakeDriver(t *testing.T, d *fakeDriver) string {
	t.Helper()
	name := fmt.Sprintf("db-fake-%d", fakeDriverSeq.Add(1))
	sql.Register(name, d)
	return name
}

func TestResolvePoolSettings(t *testing.T) {
	t.Parallel()

	assert.Equal(t, DefaultMaxOpenConns, resolveInt(0, DefaultMaxOpenConns))
	assert.Equal(t, 0, resolveInt(-1, DefaultMaxOpenConns))
	assert.Equal(t, 7, resolveInt(7, DefaultMaxOpenConns))

	assert.Equal(t, DefaultConnMaxLifetime, resolveDuration(0, DefaultConnMaxLifetime))
	assert.Equal(t, time.Duration(0), resolveDuration(-1, DefaultConnMaxLifetime))
	assert.Equal(t, time.Minute, resolveDuration(time.Minute, DefaultConnMaxLifetime))
}

func TestNewDBContextValidation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, err := NewDBContext(ctx, nil)
	require.ErrorContains(t, err, "configuration is nil")

	_, err = NewDBContext(ctx, &DBConf{})
	require.ErrorContains(t, err, "type is required")

	_, err = NewDBContext(ctx, &DBConf{Type: "mysql"})
	require.ErrorContains(t, err, "dsn is required")

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = NewDBContext(canceled, &DBConf{Type: "mysql", Dsn: "dsn"})
	require.ErrorContains(t, err, "context already done")

	_, err = NewDBContext(ctx, &DBConf{Type: "db-no-such-driver", Dsn: "dsn"})
	require.ErrorContains(t, err, "db: open")
}

func TestNewDBContextPingFailureClosesPool(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{pingErr: errors.New("ping boom")})
	db, err := NewDBContext(context.Background(), &DBConf{Type: driverName, Dsn: "dsn"})
	require.Nil(t, db)
	require.ErrorContains(t, err, "db: ping: ping boom")
}

func TestNewDBContextConnectTimeout(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{pingBlock: true})
	start := time.Now()
	db, err := NewDBContext(context.Background(), &DBConf{
		Type:           driverName,
		Dsn:            "dsn",
		ConnectTimeout: 10 * time.Millisecond,
	})
	require.Nil(t, db)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
}

func TestNewDBContextOpenFailure(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{openErr: errors.New("open boom")})
	_, err := NewDBContext(context.Background(), &DBConf{Type: driverName, Dsn: "dsn"})
	require.ErrorContains(t, err, "db: ping: open boom")
}

func TestNewDBContextSuccess(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{})
	//nolint:staticcheck // nil context is an explicit supported fallback of NewDBContext.
	pool, err := NewDBContext(nil, &DBConf{Type: driverName, Dsn: "dsn"})
	require.NoError(t, err)
	require.NotNil(t, pool)
	defer func() { require.NoError(t, CloseDB(pool)) }()

	assert.Equal(t, DefaultMaxOpenConns, pool.Stats().MaxOpenConnections)
}

func TestNewDBContextPoolOverrides(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{})

	pool, err := NewDBContext(context.Background(), &DBConf{
		Type:         driverName,
		Dsn:          "dsn",
		MaxOpenConns: 7,
	})
	require.NoError(t, err)
	require.NotNil(t, pool)
	assert.Equal(t, 7, pool.Stats().MaxOpenConnections)
	require.NoError(t, CloseDB(pool))

	unlimited, err := NewDBContext(context.Background(), &DBConf{
		Type:         driverName,
		Dsn:          "dsn",
		MaxOpenConns: -1,
	})
	require.NoError(t, err)
	require.NotNil(t, unlimited)
	assert.Equal(t, 0, unlimited.Stats().MaxOpenConnections)
	require.NoError(t, CloseDB(unlimited))
}

func TestCloseDBNilAndIdempotent(t *testing.T) {
	t.Parallel()

	require.NoError(t, CloseDB(nil))

	driverName := registerFakeDriver(t, &fakeDriver{})
	pool, err := NewDBContext(context.Background(), &DBConf{Type: driverName, Dsn: "dsn"})
	require.NoError(t, err)
	require.NoError(t, CloseDB(pool))
	require.NoError(t, CloseDB(pool)) // sqlx.DB.Close (embedded sql.DB) is idempotent
}

func TestCloseDBReturnsDriverError(t *testing.T) {
	t.Parallel()

	driverName := registerFakeDriver(t, &fakeDriver{closeErr: errors.New("close boom")})
	pool, err := NewDBContext(context.Background(), &DBConf{Type: driverName, Dsn: "dsn"})
	require.NoError(t, err)
	require.NotNil(t, pool)

	err = CloseDB(pool)
	require.ErrorContains(t, err, "db: close connection pool: close boom")
}
