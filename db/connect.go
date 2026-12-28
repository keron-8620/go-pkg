package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// Default connection-pool parameters, applied when DBConf leaves the matching
// field at zero.
const (
	DefaultMaxIdleConns    = 10
	DefaultMaxOpenConns    = 100
	DefaultConnMaxLifetime = time.Hour
	DefaultConnMaxIdleTime = 30 * time.Minute
	// DefaultConnectTimeout bounds the fail-fast PingContext call when
	// DBConf.ConnectTimeout is zero.
	DefaultConnectTimeout = 5 * time.Second
)

// DBConf is the database connection configuration. Type is the database/sql
// driver name (for example "mysql") and Dsn is the driver-specific data source
// name. A zero pool setting uses the corresponding Default* value; a negative
// setting disables the limit (database/sql semantics).
//
// ConnectTimeout bounds the initial PingContext. Zero uses
// DefaultConnectTimeout (5s); a negative value leaves the timeout to ctx.
type DBConf struct {
	Type            string        `yaml:"type" json:"type"`
	Dsn             string        `yaml:"dsn" json:"dsn"`
	MaxIdleConns    int           `yaml:"max_idle_conns" json:"max_idle_conns"`
	MaxOpenConns    int           `yaml:"max_open_conns" json:"max_open_conns"`
	ConnMaxLifetime time.Duration `yaml:"conn_max_lifetime" json:"conn_max_lifetime"`
	ConnMaxIdleTime time.Duration `yaml:"conn_max_idle_time" json:"conn_max_idle_time"`
	ConnectTimeout  time.Duration `yaml:"connect_timeout" json:"connect_timeout"`
}

func (c *DBConf) validate() error {
	if c == nil {
		return errors.New("db: configuration is nil")
	}
	if c.Type == "" {
		return errors.New("db: type is required")
	}
	if c.Dsn == "" {
		return errors.New("db: dsn is required")
	}
	return nil
}

// 0 表示使用默认值；<0 表示交给 database/sql 的“无限制/禁用”语义（即 0）。
func resolveInt(v, def int) int {
	switch {
	case v == 0:
		return def
	case v < 0:
		return 0
	default:
		return v
	}
}

func resolveDuration(v, def time.Duration) time.Duration {
	switch {
	case v == 0:
		return def
	case v < 0:
		return 0
	default:
		return v
	}
}

// NewDBContext 创建连接池并立即验证一次连通性（fail-fast）。
func NewDBContext(ctx context.Context, c *DBConf) (*sqlx.DB, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("db: context already done: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}

	db, err := sqlx.Open(c.Type, c.Dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open: %w", err)
	}

	db.SetMaxIdleConns(resolveInt(c.MaxIdleConns, DefaultMaxIdleConns))
	db.SetMaxOpenConns(resolveInt(c.MaxOpenConns, DefaultMaxOpenConns))
	db.SetConnMaxLifetime(resolveDuration(c.ConnMaxLifetime, DefaultConnMaxLifetime))
	db.SetConnMaxIdleTime(resolveDuration(c.ConnMaxIdleTime, DefaultConnMaxIdleTime))

	if timeout := resolveDuration(c.ConnectTimeout, DefaultConnectTimeout); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}

	return db, nil
}

// CloseDB closes the connection pool. It is safe to call with a nil *sqlx.DB
// (no-op) and safe to call multiple times; sqlx.DB.Close (via the embedded
// sql.DB) is idempotent.
// Callers should not ignore the returned error, e.g. avoid
// `defer CloseDB(db)`; handle it at shutdown where errors can be reported.
func CloseDB(db *sqlx.DB) error {
	if db == nil {
		return nil
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("db: close connection pool: %w", err)
	}
	return nil
}
