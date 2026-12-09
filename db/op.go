package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// DBTimeout holds database operation timeout parameters.
type DBTimeout struct {
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	ListTimeout  time.Duration
}

// DBSlowThreshold holds database slow query thresholds -- used only for log alerts, not for control flow.
type DBSlowThreshold struct {
	ReadSlow  time.Duration // single-record slow query threshold
	WriteSlow time.Duration // write slow query threshold
	ListSlow  time.Duration // list slow query threshold
}

// DBOpKind labels the database operation kind and determines which timeout and slow query threshold to use.
type DBOpKind int

// Database operation kinds, used to select the per-kind timeout and slow-query threshold.
// Values outside OpRead/OpWrite/OpList are treated as OpRead by Timeout,
// SlowThreshold and Label; use Valid to reject programmer errors explicitly.
const (
	OpRead DBOpKind = iota
	OpWrite
	OpList
)

// Valid reports whether k is one of the declared operation kinds.
func (k DBOpKind) Valid() bool {
	return k == OpRead || k == OpWrite || k == OpList
}

// defaultDBOpTimeout is used when the configured duration for an operation kind is unset (zero or
// negative). context.WithTimeout with a non-positive duration expires immediately, so falling back
// to this default keeps an incomplete configuration from failing every database and policy call.
const defaultDBOpTimeout = 5 * time.Second

// defaultSlowThreshold is the fallback slow-query threshold; it only controls log verbosity.
const defaultSlowThreshold = time.Second

// Timeout returns the configured timeout for the operation kind, falling back to
// defaultDBOpTimeout when the configuration is nil or non-positive.
func (k DBOpKind) Timeout(t *DBTimeout) time.Duration {
	if t == nil {
		return defaultDBOpTimeout
	}
	var configured time.Duration
	switch k {
	case OpWrite:
		configured = t.WriteTimeout
	case OpList:
		configured = t.ListTimeout
	default:
		configured = t.ReadTimeout
	}
	if configured <= 0 {
		return defaultDBOpTimeout
	}
	return configured
}

// SlowThreshold returns the configured slow-query threshold for the operation
// kind, falling back to defaultSlowThreshold when unset or non-positive.
func (k DBOpKind) SlowThreshold(t *DBSlowThreshold) time.Duration {
	if t == nil {
		return defaultSlowThreshold
	}
	var configured time.Duration
	switch k {
	case OpWrite:
		configured = t.WriteSlow
	case OpList:
		configured = t.ListSlow
	default:
		configured = t.ReadSlow
	}
	if configured <= 0 {
		return defaultSlowThreshold
	}
	return configured
}

// Label returns the operation kind as used in log attributes ("read", "write", "list").
func (k DBOpKind) Label() string {
	switch k {
	case OpWrite:
		return "write"
	case OpList:
		return "list"
	default:
		return "read"
	}
}

// RunDBOp uniformly wraps timeout control, duration accounting, slow query alerts, and error log wrapping for database operations,
// eliminating duplicated boilerplate across repository methods. op is the operation name (e.g. "find user model");
// error logs and wrapped messages use the form "<op>: database operation failed"; operation arguments (conditions/fields, etc.)
// can be passed via attrs and are emitted in slow query alerts, failure, and not-found logs to ease production troubleshooting.
// Invalid kind values are rejected with an error instead of silently using the read configuration.
func RunDBOp(
	ctx context.Context,
	logger *slog.Logger,
	timeouts *DBTimeout,
	slow *DBSlowThreshold,
	kind DBOpKind,
	op string,
	fn func(context.Context) error,
	attrs ...slog.Attr,
) error {
	if !kind.Valid() {
		return fmt.Errorf("db: invalid operation kind %d", kind)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	startTime := time.Now()
	slowThreshold := kind.SlowThreshold(slow)

	dbCtx, cancel := context.WithTimeout(ctx, kind.Timeout(timeouts))
	defer cancel()

	opStart := time.Now()
	err := fn(dbCtx)
	opDuration := time.Since(opStart)

	if err != nil {
		err = MapError(err)
		if errors.Is(err, ErrRecordNotFound) {
			if logger.Enabled(ctx, slog.LevelDebug) {
				logAttrs := make([]slog.Attr, 0, 4+len(attrs))
				logAttrs = append(logAttrs,
					slog.String("op_kind", kind.Label()),
					slog.Duration("op_duration", opDuration),
				)
				logAttrs = append(logAttrs, attrs...)
				logger.LogAttrs(
					ctx,
					slog.LevelDebug,
					op+": record not found",
					logAttrs...,
				)
			}
			return err
		}
		logAttrs := make([]slog.Attr, 0, 6+len(attrs))
		logAttrs = append(logAttrs,
			slog.Any("error", err),
			slog.String("op_kind", kind.Label()),
			slog.Duration("op_duration", opDuration),
			slog.Duration("total_duration", time.Since(startTime)),
		)
		logAttrs = append(logAttrs, attrs...)
		logLevel := slog.LevelError
		if errors.Is(err, ErrInvalidListOption) {
			// Client input errors are expected and must not pollute error metrics.
			logLevel = slog.LevelWarn
		}
		logger.LogAttrs(
			ctx,
			logLevel,
			op+": database operation failed",
			logAttrs...,
		)
		return fmt.Errorf("%s: %w", op+": database operation failed", err)
	}
	if opDuration > slowThreshold {
		logAttrs := make([]slog.Attr, 0, 5+len(attrs))
		logAttrs = append(logAttrs,
			slog.String("op_kind", kind.Label()),
			slog.Duration("op_duration", opDuration),
			slog.Duration("threshold", slowThreshold),
		)
		logAttrs = append(logAttrs, attrs...)
		logger.LogAttrs(
			ctx,
			slog.LevelWarn,
			op+": database operation exceeded the slow query threshold and may affect performance",
			logAttrs...,
		)
	}
	return nil
}
