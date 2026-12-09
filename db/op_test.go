package db

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func TestDBOpKindTimeout(t *testing.T) {
	t.Parallel()

	timeouts := &DBTimeout{ReadTimeout: time.Second, WriteTimeout: 2 * time.Second, ListTimeout: 3 * time.Second}
	assert.Equal(t, time.Second, OpRead.Timeout(timeouts))
	assert.Equal(t, 2*time.Second, OpWrite.Timeout(timeouts))
	assert.Equal(t, 3*time.Second, OpList.Timeout(timeouts))

	assert.Equal(t, defaultDBOpTimeout, OpRead.Timeout(nil))
	assert.Equal(t, defaultDBOpTimeout, OpRead.Timeout(&DBTimeout{ReadTimeout: -1}))
	assert.Equal(t, time.Second, DBOpKind(99).Timeout(&DBTimeout{ReadTimeout: time.Second}))
}

func TestDBOpKindSlowThreshold(t *testing.T) {
	t.Parallel()

	slow := &DBSlowThreshold{ReadSlow: time.Millisecond, WriteSlow: 2 * time.Millisecond, ListSlow: 3 * time.Millisecond}
	assert.Equal(t, time.Millisecond, OpRead.SlowThreshold(slow))
	assert.Equal(t, 2*time.Millisecond, OpWrite.SlowThreshold(slow))
	assert.Equal(t, 3*time.Millisecond, OpList.SlowThreshold(slow))

	assert.Equal(t, defaultSlowThreshold, OpRead.SlowThreshold(nil))
	assert.Equal(t, defaultSlowThreshold, OpWrite.SlowThreshold(&DBSlowThreshold{WriteSlow: -1}))
	assert.Equal(t, time.Second, DBOpKind(99).SlowThreshold(&DBSlowThreshold{ReadSlow: time.Second}))
}

func TestDBOpKindLabel(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "read", OpRead.Label())
	assert.Equal(t, "write", OpWrite.Label())
	assert.Equal(t, "list", OpList.Label())
	assert.Equal(t, "read", DBOpKind(99).Label())
}

func TestDBOpKindValid(t *testing.T) {
	t.Parallel()

	assert.True(t, OpRead.Valid())
	assert.True(t, OpWrite.Valid())
	assert.True(t, OpList.Valid())
	assert.False(t, DBOpKind(-1).Valid())
	assert.False(t, DBOpKind(99).Valid())
}

func TestRunDBOpRejectsInvalidKind(t *testing.T) {
	t.Parallel()

	called := false
	err := RunDBOp(context.Background(), nil, nil, nil, DBOpKind(99), "invalid", func(context.Context) error {
		called = true
		return nil
	})
	require.ErrorContains(t, err, "invalid operation kind 99")
	assert.False(t, called)
}

func TestRunDBOpSuccess(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	ran := false
	err := RunDBOp(context.Background(), newTestLogger(&buf), nil, nil, OpRead, "find user", func(context.Context) error {
		ran = true
		return nil
	})
	require.NoError(t, err)
	assert.True(t, ran)
	assert.Empty(t, buf.String())
}

func TestRunDBOpMapsErrorAndLogs(t *testing.T) {
	t.Parallel()

	raw := errors.New("boom")
	var buf bytes.Buffer
	err := RunDBOp(context.Background(), newTestLogger(&buf), nil, nil, OpWrite, "save user",
		func(context.Context) error { return raw },
		slog.String("user_id", "42"),
	)
	require.Error(t, err)
	assert.ErrorContains(t, err, "save user: database operation failed")
	assert.ErrorIs(t, err, raw)

	e, ok := errorx.FromError(err)
	require.True(t, ok)
	assert.Equal(t, errorx.CodeDBError, e.Code())

	logged := buf.String()
	assert.Contains(t, logged, "level=ERROR")
	assert.Contains(t, logged, "save user: database operation failed")
	assert.Contains(t, logged, "op_kind=write")
	assert.Contains(t, logged, "user_id=42")
}

func TestRunDBOpRecordNotFoundUsesDebug(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	err := RunDBOp(context.Background(), newTestLogger(&buf), nil, nil, OpRead, "find user",
		func(context.Context) error { return sql.ErrNoRows })
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRecordNotFound)

	logged := buf.String()
	assert.Contains(t, logged, "level=DEBUG")
	assert.Contains(t, logged, "record not found")
	assert.NotContains(t, logged, "level=ERROR")
}

func TestRunDBOpInvalidListOptionIsBadRequest(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	err := RunDBOp(context.Background(), newTestLogger(&buf), nil, nil, OpList, "list users",
		func(context.Context) error {
			return errors.Join(ErrInvalidListOption, errors.New("bad order_by"))
		})
	require.Error(t, err)

	e, ok := errorx.FromError(err)
	require.True(t, ok)
	assert.Equal(t, errorx.CodeInvalidParam, e.Code())
	assert.Equal(t, 400, e.HTTPStatus())
	assert.Contains(t, buf.String(), "level=WARN")
	assert.NotContains(t, buf.String(), "level=ERROR")
	assert.Contains(t, buf.String(), "list users: database operation failed")
}

func TestRunDBOpTimeout(t *testing.T) {
	t.Parallel()

	timeouts := &DBTimeout{ReadTimeout: 10 * time.Millisecond}
	start := time.Now()
	err := RunDBOp(context.Background(), newTestLogger(&bytes.Buffer{}), timeouts, nil, OpRead, "find user",
		func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})
	require.Error(t, err)
	assert.Less(t, time.Since(start), time.Second)

	e, ok := errorx.FromError(err)
	require.True(t, ok)
	assert.Equal(t, errorx.CodeDeadlineExceeded, e.Code())
}

func TestRunDBOpSlowQueryLogsWarning(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	slow := &DBSlowThreshold{ListSlow: time.Nanosecond}
	err := RunDBOp(context.Background(), newTestLogger(&buf), nil, slow, OpList, "list users",
		func(context.Context) error {
			time.Sleep(2 * time.Millisecond)
			return nil
		})
	require.NoError(t, err)

	logged := buf.String()
	assert.Contains(t, logged, "level=WARN")
	assert.Contains(t, logged, "exceeded the slow query threshold")
	assert.Contains(t, logged, "op_kind=list")
	assert.Contains(t, logged, "threshold=")
}

func TestRunDBOpDefaultsNilContextAndLogger(t *testing.T) {
	t.Parallel()

	// Must not panic; nil context/logger fall back to Background and slog.Default.
	//nolint:staticcheck // nil context/logger are explicit supported fallbacks of RunDBOp.
	err := RunDBOp(nil, nil, nil, nil, OpRead, "find user", func(ctx context.Context) error {
		if ctx == nil {
			return errors.New("operation received a nil context")
		}
		return nil
	})
	require.NoError(t, err)
}
