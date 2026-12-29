package errorx

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBizCode_Basics(t *testing.T) {
	code := CodeInvalidParam
	assert.Equal(t, 1000001, code.Int())
	assert.Equal(t, "1000001", code.String())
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
}

func TestBizCode_SevenDigitRanges(t *testing.T) {
	// X 决定类别；SSS（服务号）与 NNN（序号）不参与分类。
	cases := []struct {
		code        BizCode
		client      bool
		server      bool
		dependency  bool
		business    bool
		defaultHTTP int
	}{
		{code: 1_000_000, client: true, defaultHTTP: httpStatusBadRequest},
		{code: 1_001_001, client: true, defaultHTTP: httpStatusBadRequest},
		{code: 1_999_999, client: true, defaultHTTP: httpStatusBadRequest},
		{code: 2_000_000, server: true, defaultHTTP: httpStatusInternalServerError},
		{code: 2_042_001, server: true, defaultHTTP: httpStatusInternalServerError},
		{code: 2_999_999, server: true, defaultHTTP: httpStatusInternalServerError},
		{code: 3_000_000, dependency: true, defaultHTTP: httpStatusBadGateway},
		{code: 3_001_001, dependency: true, defaultHTTP: httpStatusBadGateway},
		{code: 3_999_999, dependency: true, defaultHTTP: httpStatusBadGateway},
		{code: 4_000_000, business: true, defaultHTTP: httpStatusBadRequest},
		{code: 4_001_001, business: true, defaultHTTP: httpStatusBadRequest},
		{code: 4_999_999, business: true, defaultHTTP: httpStatusBadRequest},
		{code: 999_999, defaultHTTP: httpStatusInternalServerError},
		{code: 5_000_000, defaultHTTP: httpStatusInternalServerError},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.client, tc.code.IsClientError(), "code %d", tc.code)
		assert.Equal(t, tc.server, tc.code.IsServerError(), "code %d", tc.code)
		assert.Equal(t, tc.dependency, tc.code.IsDependencyError(), "code %d", tc.code)
		assert.Equal(t, tc.business, tc.code.IsBusinessError(), "code %d", tc.code)
		assert.Equal(t, tc.defaultHTTP, testRegistry.HTTPStatus(tc.code), "code %d", tc.code)
	}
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
		{CodeValidationFailed, http.StatusBadRequest},
		{CodeSystemError, http.StatusInternalServerError},
		{CodeNoContext, http.StatusInternalServerError},
		{CodeBusinessError, http.StatusBadRequest},
		// 内置码显式映射：未登记的自定义码按 X 分类兜底（1/4 → 400、2 → 500、3 → 502）。
		{BizCode(1_001_001), http.StatusBadRequest},
		{BizCode(2_001_001), http.StatusInternalServerError},
		{BizCode(3_001_001), http.StatusBadGateway},
		{BizCode(4_001_001), http.StatusBadRequest},
		{BizCode(999_999), http.StatusInternalServerError},   // 未知
		{BizCode(5_000_001), http.StatusInternalServerError}, // 未知
	}

	for _, tt := range tests {
		assert.Equal(t, tt.expectedStatus, testRegistry.HTTPStatus(tt.code), "code %d http status mismatch", tt.code)
	}

	// HTTPStatus(*Error) helper
	assert.Equal(t, http.StatusOK, (*Error)(nil).HTTPStatus())
	assert.Equal(t, http.StatusNotFound, testRegistry.New(CodeResourceNotFound, "").HTTPStatus())
}

func TestRegisterHTTPStatus(t *testing.T) {
	customCode := BizCode(4_001_001)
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
	customCode := BizCode(4_001_002)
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
	assert.Equal(t, "唯一性约束冲突", testRegistry.Message(CodeDuplicatedKey))
	assert.Equal(t, "SSH连接失败", testRegistry.Message(CodeSSHConnectionFailed))
}
