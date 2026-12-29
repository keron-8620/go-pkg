package errorx

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistry_WrapAt(t *testing.T) {
	cause := errors.New("upstream down")
	err := testRegistry.WrapAt(cause, CodeExternalError, "依赖不可用", 0)
	require.NotNil(t, err)
	assert.Equal(t, CodeExternalError, err.Code())
	assert.Equal(t, "依赖不可用", err.Msg())
	assert.ErrorIs(t, err, cause)

	funcName, _ := stackTopLine(t, err)
	assert.Contains(t, funcName, "TestRegistry_WrapAt")
	assert.NotContains(t, funcName, "errorx.wrap")

	assert.Nil(t, testRegistry.WrapAt(nil, CodeExternalError, "", 0))
}

func TestRegistry_Reclassify(t *testing.T) {
	inner := testRegistry.New(CodeSystemError, "boom").WithPublicMessage("old public")
	assert.NotEmpty(t, inner.Stack())

	got := testRegistry.Reclassify(inner, CodeExternalError)
	require.NotNil(t, got)
	assert.NotSame(t, inner, got)
	assert.Equal(t, CodeExternalError, got.Code())
	assert.Equal(t, testRegistry.Message(CodeExternalError), got.Msg())
	assert.Equal(t, testRegistry.HTTPStatus(CodeExternalError), got.HTTPStatus())
	assert.Empty(t, got.PublicMsg())
	assert.NotEmpty(t, got.Stack(), "existing stack must be preserved")

	// 原实例不受影响。
	assert.Equal(t, CodeSystemError, inner.Code())
	assert.Equal(t, "old public", inner.PublicMsg())

	assert.Nil(t, testRegistry.Reclassify(nil, CodeSystemError))
}

func TestRegistry_ReclassifyAtAddsStack(t *testing.T) {
	// 客户端错误默认不抓栈；重分类为服务端错误后应补栈。
	inner := testRegistry.New(CodeInvalidParam, "bad input")
	assert.Empty(t, inner.Stack())

	got := testRegistry.Reclassify(inner, CodeSystemError)
	assert.NotEmpty(t, got.Stack())
	funcName, _ := stackTopLine(t, got)
	assert.Contains(t, funcName, "TestRegistry_ReclassifyAtAddsStack")

	// skip=1 时栈顶是调用方的上一帧（此处为 testing 框架），不应是 ReclassifyAt 自身。
	direct := testRegistry.ReclassifyAt(inner, CodeSystemError, 1)
	require.NotNil(t, direct)
	assert.NotContains(t, direct.Stack(), "Registry).ReclassifyAt")
}

func TestRegistry_ReclassifyDetailsRedaction(t *testing.T) {
	t.Run("sensitive to non-sensitive clears details", func(t *testing.T) {
		inner := testRegistry.New(CodeSystemError, "secret internal").
			WithPublicMessage("old public").
			WithDetails("trace-1", map[string]any{"sql": "SELECT secret"}).
			WithField("dsn", "postgres://user:pass@host/db")

		got := testRegistry.Reclassify(inner, CodeInvalidParam)
		require.NotNil(t, got)
		assert.Empty(t, got.Details(), "sensitive details must not survive reclassification to a public error")
		assert.Empty(t, got.PublicMsg())
		assert.Equal(t, inner.Metadata(), got.Metadata(), "metadata is internal diagnostics and stays intact")
		assert.NotEmpty(t, got.Stack(), "existing stack must be preserved")

		// 原实例保持不变。
		assert.Len(t, inner.Details(), 2)
		assert.Equal(t, "old public", inner.PublicMsg())
	})

	t.Run("non-sensitive to non-sensitive keeps details", func(t *testing.T) {
		inner := testRegistry.New(CodeInvalidParam, "bad input").WithDetails("field age")
		got := testRegistry.Reclassify(inner, CodeBusinessError)
		require.NotNil(t, got)
		assert.Equal(t, []any{"field age"}, got.Details())
	})

	t.Run("sensitive to sensitive keeps details", func(t *testing.T) {
		inner := testRegistry.New(CodeSystemError, "secret").WithDetails("trace-1")
		got := testRegistry.Reclassify(inner, CodeExternalError)
		require.NotNil(t, got)
		assert.Equal(t, []any{"trace-1"}, got.Details())
	})
}

func TestError_WithMessage(t *testing.T) {
	inner := testRegistry.New(CodeInvalidParam, "old").WithPublicMessage("old public")
	got := inner.WithMessage("new detail")
	require.NotNil(t, got)
	assert.NotSame(t, inner, got)
	assert.Equal(t, "new detail", got.Msg())
	assert.Empty(t, got.PublicMsg())
	assert.Equal(t, "old", inner.Msg())
	assert.Equal(t, "old public", inner.PublicMsg())

	var nilErr *Error
	assert.Nil(t, nilErr.WithMessage("x"))
}
