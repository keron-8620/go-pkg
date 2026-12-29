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
	e := testRegistry.New(CodeInvalidParam, "").WithDetails("a", 1)
	got := e.Details()
	assert.Equal(t, []any{"a", 1}, got)
	got[0] = "changed"
	assert.Equal(t, []any{"a", 1}, e.Details(), "caller mutation must not affect the error")
}

func TestHTTPStatus_ServiceUnavailable(t *testing.T) {
	assert.Equal(t, httpStatusServiceUnavailable, testRegistry.HTTPStatus(CodeCacheError))
	assert.Equal(t, httpStatusServiceUnavailable, testRegistry.HTTPStatus(CodeMQError))
	assert.Equal(t, httpStatusServiceUnavailable, testRegistry.HTTPStatus(BizCode(3_000_011)))
}

func TestResponseMessage_EmptyMsgFallsBackToCodeMessage(t *testing.T) {
	e := &Error{data: &errorData{code: CodeInvalidParam}}
	assert.Equal(t, testRegistry.Message(CodeInvalidParam), responseMessage(e))
}

func TestSetLogger(t *testing.T) {
	t.Cleanup(func() { testRegistry.SetLogger(nil) })

	testRegistry.SetLogger(nil)
	assert.Same(t, slog.Default(), testRegistry.Logger())

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	testRegistry.SetLogger(logger)
	assert.Same(t, logger, testRegistry.Logger())

	testRegistry.logWarn("p3-warn", "key", "value")
	testRegistry.logError("p3-error", "key", "value")
	out := buf.String()
	assert.Contains(t, out, "p3-warn")
	assert.Contains(t, out, "p3-error")

	testRegistry.SetLogger(nil)
	assert.Same(t, slog.Default(), testRegistry.Logger())
}
