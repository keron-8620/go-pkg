package errorx

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// captureSlog 将全局 slog 默认输出临时重定向到缓冲区，并在测试结束时恢复。
// slog.SetDefault 会把标准库 log 包的输出桥接到新 handler；而恢复默认 logger 时，
// 若其 handler 是 defaultHandler，log.SetOutput 不会被重置，导致后续测试的
// slog 输出被静默丢弃。因此恢复时必须同时还原 log 包的 writer 与 flags。
func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	originalLogger := slog.Default()
	originalWriter := log.Writer()
	originalFlags := log.Flags()
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(originalLogger)
		log.SetOutput(originalWriter)
		log.SetFlags(originalFlags)
	})
	return &buf
}

type mockResponseContext struct {
	called     bool
	statusCode int
	body       map[string]any
}

func (m *mockResponseContext) AbortWithStatusJSON(code int, jsonObj any) {
	m.called = true
	m.statusCode = code
	switch body := jsonObj.(type) {
	case ErrorResponse:
		m.body = map[string]any{"code": body.Code, "msg": body.Msg, "data": body.Data}
	default:
		panic(fmt.Sprintf("unexpected response body type %T", jsonObj))
	}
}

func TestRespondWithError_NilInputs(t *testing.T) {
	buf := captureSlog(t)

	// 1. nil context, nil error
	testRegistry.RespondWithError(nil, nil)

	// 2. non-nil context, nil error
	mock := &mockResponseContext{}
	testRegistry.RespondWithError(mock, nil)
	assert.False(t, mock.called)

	// 3. nil context, non-nil error：无法写回响应时必须留下日志
	testRegistry.RespondWithError(nil, testRegistry.New(CodeInvalidParam, ""))
	assert.False(t, mock.called)
	assert.Contains(t, buf.String(), "nil response context")
	assert.Contains(t, buf.String(), "参数校验失败")
}

func TestRespondWithError_BizError(t *testing.T) {
	mock := &mockResponseContext{}
	err := testRegistry.New(CodeInvalidParam, "用户名不能为空")

	testRegistry.RespondWithError(mock, err)
	assert.True(t, mock.called)
	assert.Equal(t, http.StatusBadRequest, mock.statusCode)
	assert.Equal(t, CodeInvalidParam.Int(), mock.body["code"])
	assert.Equal(t, "用户名不能为空", mock.body["msg"])
	assert.Nil(t, mock.body["data"])
}

func TestRespondWithError_WithDetails(t *testing.T) {
	mock := &mockResponseContext{}
	err := testRegistry.New(CodeValidationFailed, "").WithDetails("email invalid", "age must be positive")

	testRegistry.RespondWithError(mock, err)
	assert.True(t, mock.called)
	assert.Equal(t, http.StatusBadRequest, mock.statusCode)
	assert.Equal(t, CodeValidationFailed.Int(), mock.body["code"])
	assert.Equal(t, testRegistry.Message(CodeValidationFailed), mock.body["msg"])

	details, ok := mock.body["data"].([]any)
	assert.True(t, ok)
	assert.Len(t, details, 2)
	assert.Contains(t, details, "email invalid")
	assert.Contains(t, details, "age must be positive")
}

func TestRespondWithError_StandardError(t *testing.T) {
	buf := captureSlog(t)
	mock := &mockResponseContext{}
	rawErr := errors.New("raw database dead lock error")

	testRegistry.RespondWithError(mock, rawErr)
	assert.True(t, mock.called)
	assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
	assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Nil(t, mock.body["data"])
	assert.Contains(t, buf.String(), "raw database dead lock error")
}

func TestRespondWithError_WrappedError(t *testing.T) {
	mock := &mockResponseContext{}
	inner := testRegistry.New(CodeForbidden, "无权访问该资源")
	wrapped := fmt.Errorf("middleware auth check failed: %w", inner)

	testRegistry.RespondWithError(mock, wrapped)
	assert.True(t, mock.called)
	assert.Equal(t, http.StatusForbidden, mock.statusCode)
	assert.Equal(t, CodeForbidden.Int(), mock.body["code"])
	assert.Equal(t, "无权访问该资源", mock.body["msg"])
	assert.Nil(t, mock.body["data"])
}

func TestRespondWithError_AutoLog(t *testing.T) {
	buf := captureSlog(t)
	testRegistry.SetAutoLog(true)
	t.Cleanup(func() { testRegistry.SetAutoLog(true) })

	// 5xx：自动记录错误日志
	testRegistry.RespondWithError(&mockResponseContext{}, errors.New("connection reset by peer"))
	assert.Contains(t, buf.String(), "responding with server error")
	assert.Contains(t, buf.String(), "connection reset by peer")

	// 4xx：不记录
	buf.Reset()
	testRegistry.RespondWithError(&mockResponseContext{}, testRegistry.New(CodeInvalidParam, ""))
	assert.Empty(t, buf.String())

	// 关闭自动日志后 5xx 也不记录
	buf.Reset()
	testRegistry.SetAutoLog(false)
	testRegistry.RespondWithError(&mockResponseContext{}, testRegistry.New(CodeSystemError, ""))
	assert.Empty(t, buf.String())
}

func TestRecover(t *testing.T) {
	buf := captureSlog(t)
	mock := &mockResponseContext{}

	assert.NotPanics(t, func() {
		defer testRegistry.Recover(mock)
		panic("unexpected boom")
	})

	assert.True(t, mock.called)
	assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
	assert.Equal(t, CodePanic.Int(), mock.body["code"])
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Contains(t, buf.String(), "系统发生未处理异常")
}

func TestRecover_NoPanic(t *testing.T) {
	mock := &mockResponseContext{}
	func() {
		defer testRegistry.Recover(mock)
	}()
	assert.False(t, mock.called)
}

func TestRecover_NilResponseContext(t *testing.T) {
	buf := captureSlog(t)

	assert.NotPanics(t, func() {
		defer testRegistry.Recover(nil)
		panic("boom without response context")
	})
	assert.Contains(t, buf.String(), "response context is nil")
	assert.Contains(t, buf.String(), "boom without response context")
}

func TestSetAutoLog(t *testing.T) {
	testRegistry.SetAutoLog(false)
	t.Cleanup(func() { testRegistry.SetAutoLog(true) })
	assert.False(t, testRegistry.AutoLog())
	testRegistry.SetAutoLog(true)
	assert.True(t, testRegistry.AutoLog())
}
