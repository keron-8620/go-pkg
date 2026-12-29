package errorx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestError_PublicMessage 验证 PublicMsg 的克隆语义与 JSON 隔离。
func TestError_PublicMessage(t *testing.T) {
	base := testRegistry.New(CodeSystemError, "内部详情：连接 db-01 失败")
	pub := base.WithPublicMessage("服务暂时不可用")
	require.NotSame(t, base, pub)
	assert.Empty(t, base.PublicMsg(), "original must not be mutated")
	assert.Equal(t, "内部详情：连接 db-01 失败", pub.Msg())
	assert.Equal(t, "服务暂时不可用", pub.PublicMsg())

	// Clone 必须复制 PublicMsg。
	clone := Clone(pub)
	assert.Equal(t, pub.PublicMsg(), clone.PublicMsg())

	// 直接 json.Marshal 遵循与 RespondWithError 相同的脱敏规则：
	// msg 使用 PublicMsg，内部 Msg 与 Details 不会进入响应体。
	body, err := json.Marshal(pub)
	require.NoError(t, err)
	payload := string(body)
	assert.Contains(t, payload, `"msg":"服务暂时不可用"`)
	assert.NotContains(t, payload, "内部详情：连接 db-01 失败")
	assert.NotContains(t, payload, "PublicMsg")
	assert.Contains(t, payload, `"data":null`)

	var nilErr *Error
	assert.Nil(t, nilErr.WithPublicMessage("x"))
}

// TestError_Format_NewVerbs 验证 %#v、宽度/精度与 nil 指针格式化。
func TestError_Format_NewVerbs(t *testing.T) {
	e := testRegistry.New(CodeInvalidParam, "参数错误").
		WithPublicMessage("请输入合法参数").
		WithDetails("field=age")

	// %#v 走 Go 语法表示，而不是 Error() 文本。
	goSyntax := fmt.Sprintf("%#v", e)
	assert.Contains(t, goSyntax, "errorx.NewRegistry(errorx.Options{}).New(errorx.BizCode(1000001)")
	assert.Contains(t, goSyntax, `errorx.NewRegistry(errorx.Options{}).New(errorx.BizCode(1000001), "参数错误")`)
	assert.Contains(t, goSyntax, `WithDetails("field=age")`)
	assert.Contains(t, goSyntax, `WithPublicMessage("请输入合法参数")`)
	// %#v 不应暴露内部状态（metadata/cause/stack）。
	assert.NotContains(t, goSyntax, "metadata")
	assert.NotContains(t, goSyntax, "cause")
	assert.NotContains(t, goSyntax, "stack")
	assert.Equal(t, "(*errorx.Error)(nil)", (*Error)(nil).GoString())

	// 整数动词支持宽度、精度与标志。
	assert.Equal(t, "1000001", fmt.Sprintf("%05d", e))
	assert.Equal(t, "1000001", fmt.Sprintf("%6d", e))
	assert.Equal(t, "1000001", fmt.Sprintf("%.6d", e))
	assert.Equal(t, "0xf4241", fmt.Sprintf("%#x", e))

	// 文本动词支持宽度与精度。
	assert.Equal(t, "error: code = 1000001 msg = 参数错误", fmt.Sprintf("%.40s", e))
	assert.Len(t, fmt.Sprintf("%.12s", e), 12)

	// %+v 包含公开文案。
	assert.Contains(t, fmt.Sprintf("%+v", e), "public_msg: 请输入合法参数")

	// nil 指针的 %#v 不再输出 Error() 文本。
	var nilErr *Error
	assert.Equal(t, "(*errorx.Error)(nil)", fmt.Sprintf("%#v", nilErr))
	assert.Equal(t, "(*errorx.Error)(nil)", fmt.Sprintf("%#v", nilErr))
}

// TestRespondWithError_PublicMessageSeparation 验证 5xx 默认不泄漏 Msg，4xx 使用用户文案。
func TestRespondWithError_PublicMessageSeparation(t *testing.T) {
	_ = captureSlog(t)
	testRegistry.SetAutoLog(true)
	t.Cleanup(func() { testRegistry.SetAutoLog(true) })

	t.Run("5xx uses PublicMsg", func(t *testing.T) {
		mock := &mockResponseContext{}
		err := testRegistry.New(CodeDBError, `select * from users where token='secret'`).
			WithPublicMessage("服务暂时不可用").
			WithDetails("trace-1")

		testRegistry.RespondWithError(mock, err)
		assert.True(t, mock.called)
		assert.Equal(t, httpStatusInternalServerError, mock.statusCode)
		assert.Equal(t, "服务暂时不可用", mock.body["msg"])
		assert.Nil(t, mock.body["data"], "5xx must not return Details")
		assert.NotContains(t, fmt.Sprint(mock.body), "secret")
		assert.NotContains(t, fmt.Sprint(mock.body), "trace-1")
	})

	t.Run("5xx without PublicMsg uses fixed safe message", func(t *testing.T) {
		mock := &mockResponseContext{}
		err := testRegistry.New(CodeDBError, "pq: password authentication failed for user \"app\"")

		testRegistry.RespondWithError(mock, err)
		assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
		assert.Nil(t, mock.body["data"])
		assert.NotContains(t, fmt.Sprint(mock.body), "password")
	})

	t.Run("4xx uses Msg", func(t *testing.T) {
		mock := &mockResponseContext{}
		testRegistry.RespondWithError(mock, testRegistry.New(CodeInvalidParam, "用户名不能为空"))
		assert.Equal(t, "用户名不能为空", mock.body["msg"])
	})

	t.Run("4xx PublicMsg wins", func(t *testing.T) {
		mock := &mockResponseContext{}
		err := testRegistry.New(CodeInvalidParam, "username check failed: empty").
			WithPublicMessage("请填写用户名")
		testRegistry.RespondWithError(mock, err)
		assert.Equal(t, "请填写用户名", mock.body["msg"])
	})

	t.Run("4xx empty Msg falls back to code message", func(t *testing.T) {
		mock := &mockResponseContext{}
		testRegistry.RespondWithError(mock, testRegistry.New(CodeInvalidParam, ""))
		assert.Equal(t, testRegistry.Message(CodeInvalidParam), mock.body["msg"])
	})
}

// TestRespondWithError_RawErrorHasNoInternalStack 验证包内不再抓取无用的 http.go 栈。
func TestRespondWithError_RawErrorHasNoInternalStack(t *testing.T) {
	buf := captureSlog(t)
	testRegistry.RespondWithError(&mockResponseContext{}, errors.New("raw upstream failure"))
	assert.NotContains(t, buf.String(), "errorx/http.go")
}

// TestRespondWithError_CodeOKFallback 验证误用 CodeOK 时不会返回 200/code=0。
func TestRespondWithError_CodeOKFallback(t *testing.T) {
	buf := captureSlog(t)
	mock := &mockResponseContext{}

	testRegistry.RespondWithError(mock, testRegistry.New(CodeOK, "ok"))
	assert.True(t, mock.called)
	assert.Equal(t, httpStatusInternalServerError, mock.statusCode)
	assert.Equal(t, CodeSystemError.Int(), mock.body["code"])
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Contains(t, buf.String(), "CodeOK")
}

// TestRecoverWithFilter 验证 filter 可按需重抛 panic。
func TestRecoverWithFilter(t *testing.T) {
	_ = captureSlog(t)

	t.Run("filter accepts", func(t *testing.T) {
		mock := &mockResponseContext{}
		assert.NotPanics(t, func() {
			defer testRegistry.RecoverWithFilter(mock, func(any) bool { return true })
			panic("boom")
		})
		assert.True(t, mock.called)
		assert.Equal(t, CodePanic.Int(), mock.body["code"])
	})

	t.Run("filter rejects re-panics", func(t *testing.T) {
		mock := &mockResponseContext{}
		assert.PanicsWithValue(t, "abort", func() {
			defer testRegistry.RecoverWithFilter(mock, func(any) bool { return false })
			panic("abort")
		})
		assert.False(t, mock.called)
	})

	t.Run("nil filter behaves like Recover", func(t *testing.T) {
		mock := &mockResponseContext{}
		assert.NotPanics(t, func() {
			defer testRegistry.RecoverWithFilter(mock, nil)
			panic("boom")
		})
		assert.True(t, mock.called)
	})
}

// TestRegisterHTTPStatus_InvalidRejected 验证非法状态码不会进入映射表。
func TestRegisterHTTPStatus_InvalidRejected(t *testing.T) {
	defer testRegistry.ResetHTTPStatuses()
	buf := captureSlog(t)

	testRegistry.RegisterHTTPStatus(CodeInvalidParam, 0)
	assert.Equal(t, httpStatusBadRequest, testRegistry.HTTPStatus(CodeInvalidParam))

	testRegistry.RegisterHTTPStatus(CodeInvalidParam, 600)
	assert.Equal(t, httpStatusBadRequest, testRegistry.HTTPStatus(CodeInvalidParam))

	for _, status := range []int{100, 200, 201, 302, 399, 204, 205, 304} {
		testRegistry.RegisterHTTPStatus(CodeInvalidParam, status)
		assert.Equal(t, httpStatusBadRequest, testRegistry.HTTPStatus(CodeInvalidParam), "status %d should be rejected", status)
	}

	testRegistry.RegisterHTTPStatuses(map[BizCode]int{
		CodeInvalidParam: 42,
		CodeMissingParam: 422,
	})
	assert.Equal(t, httpStatusBadRequest, testRegistry.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, 422, testRegistry.HTTPStatus(CodeMissingParam))
	assert.Contains(t, buf.String(), "invalid HTTP status ignored")
}

// TestCode_ServerProgrammingErrors 验证数据访问层误用类错误码归类为 2xxxxxx（500 + 抓栈）。
func TestCode_ServerProgrammingErrors(t *testing.T) {
	for code := CodeMissingWhereClause; code <= CodePreloadNotAllowed; code++ {
		assert.Equal(t, httpStatusInternalServerError, testRegistry.HTTPStatus(code), "code %d", code)
		assert.True(t, code.IsServerError(), "code %d", code)
		assert.NotEmpty(t, testRegistry.New(code, "").Stack(), "code %d should capture stack", code)
	}
}

// TestCodeDeadlineExceeded_HasStack 验证超时码归类为服务端错误并自动抓栈。
func TestCodeDeadlineExceeded_HasStack(t *testing.T) {
	e := testRegistry.New(CodeDeadlineExceeded, "")
	assert.Equal(t, httpStatusGatewayTimeout, testRegistry.HTTPStatus(e.Code()))
	assert.NotEmpty(t, e.Stack())
}

// TestWithCause_KeepsOriginalStack 验证已有栈不会被后补 cause 覆盖。
func TestWithCause_KeepsOriginalStack(t *testing.T) {
	original := testRegistry.New(CodeSystemError, "outer")
	updated := original.WithCause(errors.New("inner cause"))
	assert.Equal(t, original.Stack(), updated.Stack())
	assert.Equal(t, "inner cause", updated.Unwrap().Error())

	noStack := testRegistry.New(CodeInvalidParam, "bad").WithCause(errors.New("cause"))
	assert.Empty(t, noStack.Stack())

	assert.Same(t, original, original.WithCause(nil))

	captured := testRegistry.newErrorNoStack(CodeSystemError, "outer").WithCause(errors.New("cause"))
	assert.NotEmpty(t, captured.Stack(), "WithCause should capture stack when none exists")
	var nilErr *Error
	assert.Nil(t, nilErr.WithCause(errors.New("cause")))
}

// TestRespondWithError_ContextErrors 验证 raw/包装的 context 错误映射为 499/504。
func TestRespondWithError_ContextErrors(t *testing.T) {
	_ = captureSlog(t)
	testRegistry.SetAutoLog(true)
	t.Cleanup(func() { testRegistry.SetAutoLog(true) })

	cases := []struct {
		name   string
		err    error
		status int
		code   BizCode
	}{
		{"canceled", context.Canceled, 499, CodeCanceled},
		{"canceled wrapped", fmt.Errorf("handler: %w", context.Canceled), 499, CodeCanceled},
		{"deadline", context.DeadlineExceeded, 504, CodeDeadlineExceeded},
		{"deadline wrapped", fmt.Errorf("handler: %w", context.DeadlineExceeded), 504, CodeDeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockResponseContext{}
			testRegistry.RespondWithError(mock, tc.err)
			require.True(t, mock.called)
			assert.Equal(t, tc.status, mock.statusCode)
			assert.Equal(t, tc.code.Int(), mock.body["code"])
			assert.NotEmpty(t, mock.body["msg"])
			assert.Nil(t, mock.body["data"])
		})
	}
}

// TestError_LogValuePublicMsg 验证日志中的公开文案字段。
func TestError_LogValuePublicMsg(t *testing.T) {
	buf := captureSlog(t)
	slog.Info("test", "err", testRegistry.New(CodeSystemError, "internal detail").WithPublicMessage("safe message"))
	assert.Contains(t, buf.String(), "public_msg=")
	assert.Contains(t, buf.String(), "safe message")
	assert.Contains(t, buf.String(), "internal detail")
}

// TestRegistry_ConcurrentAccess 在 -race 下验证注册表并发安全。
func TestRegistry_ConcurrentAccess(t *testing.T) {
	defer testRegistry.ResetHTTPStatuses()
	defer testRegistry.ResetErrorMessages()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code := BizCode(5_000_000 + i)
			for j := 0; j < 100; j++ {
				testRegistry.RegisterHTTPStatus(code, 400+j%100)
				_ = testRegistry.HTTPStatus(code)
				testRegistry.RegisterErrorMessage(code, "custom")
				_ = testRegistry.Message(code)
			}
		}(i)
	}
	wg.Wait()
}
