package errorx

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestErrorAccessors_Nil(t *testing.T) {
	var e *Error
	assert.Equal(t, CodeOK, e.Code())
	assert.Empty(t, e.Msg())
	assert.Nil(t, e.Details())
	assert.Empty(t, e.PublicMsg())
}

func TestErrorDetails_ReturnsCopy(t *testing.T) {
	e := New(CodeInvalidParam, "").WithDetails("a", 1)
	got := e.Details()
	assert.Equal(t, []any{"a", 1}, got)
	got[0] = "changed"
	assert.Equal(t, []any{"a", 1}, e.Details(), "caller mutation must not affect the error")
}

func TestHTTPStatus_ServiceUnavailable(t *testing.T) {
	assert.Equal(t, httpStatusServiceUnavailable, CodeCacheError.HTTPStatus())
	assert.Equal(t, httpStatusServiceUnavailable, CodeMQError.HTTPStatus())
	assert.Equal(t, httpStatusServiceUnavailable, BizCode(30002).HTTPStatus())
}

func TestResponseMessage_EmptyMsgFallsBackToCodeMessage(t *testing.T) {
	e := &Error{data: &errorData{code: CodeInvalidParam}}
	assert.Equal(t, CodeInvalidParam.Message(), responseMessage(e, httpStatusBadRequest))
}

func TestSetLogger(t *testing.T) {
	t.Cleanup(func() { SetLogger(nil) })

	SetLogger(nil)
	assert.Same(t, slog.Default(), currentLogger())

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	SetLogger(logger)
	assert.Same(t, logger, currentLogger())

	logWarn("p3-warn", "key", "value")
	logError("p3-error", "key", "value")
	out := buf.String()
	assert.Contains(t, out, "p3-warn")
	assert.Contains(t, out, "p3-error")

	SetLogger(nil)
	assert.Same(t, slog.Default(), currentLogger())
}
