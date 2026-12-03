package errorx

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBizCode_Basics(t *testing.T) {
	code := CodeInvalidParam
	assert.Equal(t, 10001, code.Int())
	assert.Equal(t, "10001", code.String())
	assert.Equal(t, "参数校验失败", testRegistry.Message(code))

	// 分段判断
	assert.True(t, CodeOK.IsSuccess())
	assert.False(t, CodeInvalidParam.IsSuccess())

	assert.True(t, CodeInvalidParam.IsClientError())
	assert.True(t, CodeResourceNotFound.IsClientError())
	assert.True(t, CodeHostHeaderInvalid.IsClientError())
	assert.True(t, CodeTokenInvalid.IsClientError())
	assert.False(t, CodeSystemError.IsClientError())

	assert.True(t, CodeSystemError.IsServerError())
	assert.True(t, CodeDBError.IsServerError())
	assert.True(t, CodeInvalidTransaction.IsServerError())
	assert.False(t, CodeExternalError.IsServerError())

	assert.True(t, CodeExternalError.IsDependencyError())
	assert.True(t, CodeThirdPartyError.IsDependencyError())
	assert.True(t, CodeSSHConnectionFailed.IsDependencyError())
	assert.False(t, CodeBusinessError.IsDependencyError())

	assert.True(t, CodeBusinessError.IsBusinessError())
	assert.True(t, CodePreconditionFailed.IsBusinessError())
	assert.True(t, CodeDataIntegrityViolation.IsBusinessError())
	assert.False(t, CodeInvalidParam.IsBusinessError())

	// CodeRecordNotFound 是 CodeResourceNotFound 的历史别名，归属客户端错误分段
	assert.Equal(t, CodeResourceNotFound, CodeRecordNotFound)
	assert.True(t, CodeRecordNotFound.IsClientError())
}

func TestBizCode_ErrorConstructors(t *testing.T) {
	err1 := testRegistry.New(CodeInvalidParam, "")
	assert.NotNil(t, err1)
	assert.Equal(t, CodeInvalidParam, err1.Code())
	assert.Equal(t, "参数校验失败", err1.Msg())

	err2 := testRegistry.New(CodeResourceNotFound, "指定订单不存在")
	assert.NotNil(t, err2)
	assert.Equal(t, CodeResourceNotFound, err2.Code())
	assert.Equal(t, "指定订单不存在", err2.Msg())

	err3 := testRegistry.Errorf(CodeInvalidFormat, "字段 %s 格式错误", "email")
	assert.NotNil(t, err3)
	assert.Equal(t, CodeInvalidFormat, err3.Code())
	assert.Equal(t, "字段 email 格式错误", err3.Msg())
}

func TestBizCode_HTTPStatusMapping(t *testing.T) {
	tests := []struct {
		code           BizCode
		expectedStatus int
	}{
		{CodeOK, http.StatusOK},
		{CodeUnauthorized, http.StatusUnauthorized},
		{CodeTokenExpired, http.StatusUnauthorized},
		{CodeTokenInvalid, http.StatusUnauthorized},
		{CodeMissingAuth, http.StatusUnauthorized},
		{CodeTokenTypeMismatch, http.StatusUnauthorized},
		{CodeAuthFailed, http.StatusUnauthorized},
		{CodeForbidden, http.StatusForbidden},
		{CodeAccountLocked, http.StatusForbidden},
		{CodeResourceNotFound, http.StatusNotFound},
		{CodeRecordNotFound, http.StatusNotFound},
		{CodeMethodNotAllowed, http.StatusMethodNotAllowed},
		{CodeResourceAlreadyExists, http.StatusConflict},
		{CodeDuplicatedKey, http.StatusConflict},
		{CodeForeignKeyViolated, http.StatusConflict},
		{CodeOptimisticLockFailed, http.StatusConflict},
		{CodeDataIntegrityViolation, http.StatusConflict},
		{CodeCheckConstraintViolated, http.StatusConflict},
		{CodeOperationNotAllowed, http.StatusConflict},
		{CodePreconditionFailed, http.StatusPreconditionFailed},
		{CodeRequestBodyTooLarge, http.StatusRequestEntityTooLarge},
		{CodeUnsupportedMediaType, http.StatusUnsupportedMediaType},
		{CodeTooManyRequests, http.StatusTooManyRequests},
		{CodeRateLimitExceeded, http.StatusTooManyRequests},
		{CodeRequestTimeout, http.StatusRequestTimeout},
		{CodeCanceled, 499}, // nginx 扩展状态码：Client Closed Request
		{CodeTimeout, http.StatusGatewayTimeout},
		{CodeGatewayTimeout, http.StatusGatewayTimeout},
		{CodeDeadlineExceeded, http.StatusGatewayTimeout},
		{CodeExternalError, http.StatusBadGateway},
		{CodeThirdPartyError, http.StatusBadGateway},
		{CodeRPCError, http.StatusBadGateway},
		{CodeNotImplemented, http.StatusNotImplemented},
		{CodeInvalidParam, http.StatusBadRequest},
		{CodeSystemError, http.StatusInternalServerError},
		{CodeBusinessError, http.StatusBadRequest},
		{BizCode(99999), http.StatusInternalServerError}, // 未知
	}

	for _, tt := range tests {
		assert.Equal(t, tt.expectedStatus, testRegistry.HTTPStatus(tt.code), "code %d http status mismatch", tt.code)
	}

	// HTTPStatus(*Error) helper
	assert.Equal(t, http.StatusOK, (*Error)(nil).HTTPStatus())
	assert.Equal(t, http.StatusNotFound, testRegistry.New(CodeResourceNotFound, "").HTTPStatus())
}

func TestRegisterHTTPStatus(t *testing.T) {
	customCode := BizCode(49999)
	t.Cleanup(func() { testRegistry.ResetHTTPStatuses() })

	assert.Equal(t, http.StatusBadRequest, testRegistry.HTTPStatus(customCode))

	testRegistry.RegisterHTTPStatus(customCode, http.StatusTeapot)
	assert.Equal(t, http.StatusTeapot, testRegistry.HTTPStatus(customCode))

	testRegistry.RegisterHTTPStatuses(map[BizCode]int{
		customCode: http.StatusPaymentRequired,
	})
	assert.Equal(t, http.StatusPaymentRequired, testRegistry.HTTPStatus(customCode))

	// 注销后恢复默认映射
	testRegistry.UnregisterHTTPStatus(customCode)
	assert.Equal(t, http.StatusBadRequest, testRegistry.HTTPStatus(customCode))

	// 重置所有自定义映射
	testRegistry.RegisterHTTPStatus(customCode, http.StatusTeapot)
	testRegistry.RegisterHTTPStatus(CodeInvalidParam, http.StatusTeapot)
	testRegistry.ResetHTTPStatuses()
	assert.Equal(t, http.StatusBadRequest, testRegistry.HTTPStatus(customCode))
	assert.Equal(t, http.StatusBadRequest, testRegistry.HTTPStatus(CodeInvalidParam))
}

func TestRegisterErrorMessage(t *testing.T) {
	customCode := BizCode(48888)
	t.Cleanup(func() { testRegistry.ResetErrorMessages() })

	assert.Equal(t, "操作失败", testRegistry.Message(customCode))

	testRegistry.RegisterErrorMessage(customCode, "自定义业务失败提示")
	assert.Equal(t, "自定义业务失败提示", testRegistry.Message(customCode))

	testRegistry.RegisterErrorMessages(map[BizCode]string{
		customCode: "批量覆盖业务提示",
	})
	assert.Equal(t, "批量覆盖业务提示", testRegistry.Message(customCode))

	// 注销后恢复内置/默认文案
	testRegistry.UnregisterErrorMessage(customCode)
	assert.Equal(t, "操作失败", testRegistry.Message(customCode))

	// 重置所有自定义文案
	testRegistry.RegisterErrorMessage(customCode, "再次覆盖")
	testRegistry.RegisterErrorMessage(CodeInvalidParam, "临时覆盖")
	testRegistry.ResetErrorMessages()
	assert.Equal(t, "操作失败", testRegistry.Message(customCode))
	assert.Equal(t, "参数校验失败", testRegistry.Message(CodeInvalidParam))
}

func TestNewBizCodes_Messages(t *testing.T) {
	assert.Equal(t, "Host头无效", testRegistry.Message(CodeHostHeaderInvalid))
	assert.Equal(t, "检测为重放攻击", testRegistry.Message(CodeReplayAttack))
	assert.Equal(t, "时间戳已过期", testRegistry.Message(CodeTimestampExpired))
	assert.Equal(t, "无效的登录凭证", testRegistry.Message(CodeTokenInvalid))
	assert.Equal(t, "身份认证失败", testRegistry.Message(CodeAuthFailed))
	assert.Equal(t, "账号已被锁定", testRegistry.Message(CodeAccountLocked))
	assert.Equal(t, "请求的资源不存在", testRegistry.Message(CodeRecordNotFound))
	assert.Equal(t, "请求过于频繁，请稍后重试", testRegistry.Message(CodeRateLimitExceeded))
	assert.Equal(t, "唯一性约束冲突", testRegistry.Message(CodeDuplicatedKey))
	assert.Equal(t, "SSH连接失败", testRegistry.Message(CodeSSHConnectionFailed))
}
