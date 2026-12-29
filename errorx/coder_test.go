package errorx

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bizCoderError struct {
	code BizCode
}

func (e bizCoderError) Error() string    { return "biz coder error" }
func (e bizCoderError) BizCode() BizCode { return e.code }

type errorCoderError struct {
	code int
}

func (e *errorCoderError) Error() string  { return "error coder error" }
func (e *errorCoderError) ErrorCode() int { return e.code }

type bothCoderError struct {
	bizCode   BizCode
	errorCode int
}

func (e *bothCoderError) Error() string    { return "both coder error" }
func (e *bothCoderError) BizCode() BizCode { return e.bizCode }
func (e *bothCoderError) ErrorCode() int   { return e.errorCode }

// layeredError 包装 cause，用于验证 BizCoder/ErrorCoder 通过错误链被识别。
type layeredError struct {
	cause error
}

func (e layeredError) Error() string { return "layered error" }
func (e layeredError) Unwrap() error { return e.cause }

type typedNilBizCoder struct{}

func (e *typedNilBizCoder) Error() string { return "typed nil biz coder" }
func (e *typedNilBizCoder) BizCode() BizCode {
	panic("BizCode must not be called on typed-nil")
}

type typedNilErrorCoder struct{}

func (e *typedNilErrorCoder) Error() string { return "typed nil error coder" }
func (e *typedNilErrorCoder) ErrorCode() int {
	panic("ErrorCode must not be called on typed-nil")
}

func TestRespondWithError_BizCoder(t *testing.T) {
	mock := &mockResponseContext{}
	err := layeredError{cause: bizCoderError{code: CodeInvalidParam}}

	testRegistry.RespondWithError(mock, err)
	require.True(t, mock.called)
	assert.Equal(t, http.StatusBadRequest, mock.statusCode)
	assert.Equal(t, CodeInvalidParam.Int(), mock.body["code"])
	assert.Equal(t, testRegistry.Message(CodeInvalidParam), mock.body["msg"])
	assert.Nil(t, mock.body["data"])
}

func TestRespondWithError_ErrorCoder(t *testing.T) {
	mock := &mockResponseContext{}
	err := layeredError{cause: &errorCoderError{code: CodeForbidden.Int()}}

	testRegistry.RespondWithError(mock, err)
	require.True(t, mock.called)
	assert.Equal(t, http.StatusForbidden, mock.statusCode)
	assert.Equal(t, CodeForbidden.Int(), mock.body["code"])
	assert.Equal(t, testRegistry.Message(CodeForbidden), mock.body["msg"])
	assert.Nil(t, mock.body["data"])
}

func TestRespondWithError_BizCoderPreferredOverErrorCoder(t *testing.T) {
	mock := &mockResponseContext{}
	err := &bothCoderError{bizCode: CodeForbidden, errorCode: CodeInvalidParam.Int()}

	testRegistry.RespondWithError(mock, err)
	require.True(t, mock.called)
	assert.Equal(t, http.StatusForbidden, mock.statusCode)
	assert.Equal(t, CodeForbidden.Int(), mock.body["code"])
}

func TestRespondWithError_CoderCodeOKFallsThrough(t *testing.T) {
	t.Run("BizCoder CodeOK without ErrorCoder falls back to system error", func(t *testing.T) {
		mock := &mockResponseContext{}
		testRegistry.RespondWithError(mock, bizCoderError{code: CodeOK})
		require.True(t, mock.called)
		assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
		assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
		assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	})

	t.Run("BizCoder CodeOK defers to ErrorCoder", func(t *testing.T) {
		mock := &mockResponseContext{}
		err := &bothCoderError{bizCode: CodeOK, errorCode: CodeInvalidParam.Int()}
		testRegistry.RespondWithError(mock, err)
		require.True(t, mock.called)
		assert.Equal(t, http.StatusBadRequest, mock.statusCode)
		assert.Equal(t, CodeInvalidParam.Int(), mock.body["code"])
	})

	t.Run("ErrorCoder CodeOK falls back to system error", func(t *testing.T) {
		mock := &mockResponseContext{}
		testRegistry.RespondWithError(mock, &errorCoderError{code: CodeOK.Int()})
		require.True(t, mock.called)
		assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
		assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
	})
}

func TestRespondWithError_TypedNilCoderIgnored(t *testing.T) {
	captureSlog(t)

	t.Run("BizCoder", func(t *testing.T) {
		var coder *typedNilBizCoder
		var err error = coder
		mock := &mockResponseContext{}
		assert.NotPanics(t, func() {
			testRegistry.RespondWithError(mock, layeredError{cause: err})
		})
		require.True(t, mock.called)
		assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
		assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
	})

	t.Run("ErrorCoder", func(t *testing.T) {
		var coder *typedNilErrorCoder
		var err error = coder
		mock := &mockResponseContext{}
		assert.NotPanics(t, func() {
			testRegistry.RespondWithError(mock, layeredError{cause: err})
		})
		require.True(t, mock.called)
		assert.Equal(t, http.StatusInternalServerError, mock.statusCode)
		assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
	})
}
