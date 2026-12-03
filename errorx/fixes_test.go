package errorx

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stackTopLine 返回 Stack() 文本的第一帧（"函数名\n\t文件:行号" 形态中的函数名行）。
func stackTopLine(t *testing.T, e *Error) (funcName, location string) {
	t.Helper()
	text := strings.TrimSpace(e.Stack())
	require.NotEmpty(t, text, "expected non-empty stack")
	lines := strings.Split(text, "\n")
	require.GreaterOrEqual(t, len(lines), 2, "stack should contain function and location lines")
	return lines[0], strings.TrimSpace(lines[1])
}

// TestFromDBError_StackTopFrameIsCaller 验证 FromDBError 捕获的栈顶帧是业务调用方，
// 而不是 errorx 包内部的 FromDBError / wrap / newError / captureStack。
func TestFromDBError_StackTopFrameIsCaller(t *testing.T) {
	err := testRegistry.FromDBError(errors.New("boom"))
	require.NotNil(t, err)
	require.Equal(t, CodeDBError, err.Code())

	funcName, location := stackTopLine(t, err)
	assert.Contains(t, funcName, "TestFromDBError_StackTopFrameIsCaller")
	assert.Contains(t, location, "fixes_test.go")
	for _, internal := range []string{"errorx.(*Registry).FromDBError", "errorx.(*Registry).wrap", "errorx.(*Registry).newError", "errorx.captureStack"} {
		assert.NotContains(t, funcName, internal)
	}
}

// TestWrap_StackTopFrameIsCaller 验证 Wrap 同样跳过包内部帧。
func TestWrap_StackTopFrameIsCaller(t *testing.T) {
	err := testRegistry.Wrap(errors.New("upstream down"), CodeExternalError, "")
	require.NotNil(t, err)

	funcName, _ := stackTopLine(t, err)
	assert.Contains(t, funcName, "TestWrap_StackTopFrameIsCaller")
	assert.NotContains(t, funcName, "errorx.wrap")
}

// TestNewWithStack_StackTopFrameIsCaller 验证 ErrorWithStack/NewWithStack 栈顶帧语义。
func TestNewWithStack_StackTopFrameIsCaller(t *testing.T) {
	err := testRegistry.NewWithStack(CodeInvalidParam, "bad")
	require.NotNil(t, err)

	funcName, _ := stackTopLine(t, err)
	assert.Contains(t, funcName, "TestNewWithStack_StackTopFrameIsCaller")
}

// TestIsCode_ZeroAlloc 验证 IsCode 不再为每次比较分配临时 *Error。
func TestIsCode_ZeroAlloc(t *testing.T) {
	e := CodeInvalidParam.Error()
	wrapped := fmt.Errorf("layer: %w", e)
	plain := errors.New("plain")

	allocs := testing.AllocsPerRun(1000, func() {
		_ = IsCode(e, CodeInvalidParam)
		_ = IsCode(e, CodeForbidden)
		_ = IsCode(wrapped, CodeInvalidParam)
		_ = IsCode(plain, CodeInvalidParam)
	})
	assert.Zero(t, allocs, "IsCode should not allocate")
}

// TestWrap_AllocsBounded 验证 Wrap 不再重复捕获两份调用栈。
func TestWrap_AllocsBounded(t *testing.T) {
	allocs := testing.AllocsPerRun(200, func() {
		_ = Wrap(errors.New("db down"), CodeSystemError, "")
	})
	t.Logf("Wrap allocs/op = %.1f", allocs)
	assert.LessOrEqual(t, allocs, 4.0, "Wrap should not capture duplicate stacks")
}

// TestError_FormatDoesNotDuplicateMessage 验证 %+v 不会把 Msg 打印两遍。
func TestError_FormatDoesNotDuplicateMessage(t *testing.T) {
	e := New(CodeSystemError, "系统故障")
	out := fmt.Sprintf("%+v", e)
	assert.Equal(t, 1, strings.Count(out, "系统故障"), "output: %s", out)
	assert.Contains(t, out, "code = 20000")
}

// TestError_NilFormatting 验证 nil *Error 在各格式化动词下输出稳定且不 panic。
func TestError_NilFormatting(t *testing.T) {
	var e *Error
	assert.Equal(t, "<nil>", fmt.Sprint(e))
	assert.Equal(t, "<nil>", fmt.Sprintf("%v", e))
	assert.Equal(t, "<nil>", fmt.Sprintf("%+v", e))
	assert.Equal(t, "<nil>", fmt.Sprintf("%s", e))
	assert.Equal(t, `"<nil>"`, fmt.Sprintf("%q", e))
}

// TestRegisterErrorMessage_EmptyRestoresBuiltin 验证空文案等同于注销自定义文案，
// 从而解除对内置文案的遮蔽。
func TestRegisterErrorMessage_EmptyRestoresBuiltin(t *testing.T) {
	defer ResetErrorMessages()

	RegisterErrorMessage(CodeInvalidParam, "自定义参数错误")
	assert.Equal(t, "自定义参数错误", New(CodeInvalidParam, "").Msg())

	RegisterErrorMessage(CodeInvalidParam, "")
	assert.Equal(t, "参数校验失败", New(CodeInvalidParam, "").Msg())
	assert.Equal(t, "参数校验失败", CodeInvalidParam.Message())

	RegisterErrorMessages(map[BizCode]string{
		CodeInvalidParam: "批量自定义",
		CodeMissingParam: "批量自定义2",
	})
	assert.Equal(t, "批量自定义", CodeInvalidParam.Message())
	RegisterErrorMessages(map[BizCode]string{
		CodeInvalidParam: "",
		CodeMissingParam: "",
	})
	assert.Equal(t, "参数校验失败", CodeInvalidParam.Message())
	assert.Equal(t, "缺少必要参数", CodeMissingParam.Message())
}

// TestDefaultMsg_CategoryFallback 验证未登记文案的错误码按分类返回兜底文案。
func TestDefaultMsg_CategoryFallback(t *testing.T) {
	cases := map[BizCode]string{
		BizCode(19999): "请求参数有误",
		BizCode(29999): "内部服务错误",
		BizCode(39999): "依赖服务异常，请稍后重试",
		BizCode(49999): "操作失败",
		BizCode(999):   "内部服务错误",
		BizCode(59999): "内部服务错误",
	}
	for code, want := range cases {
		assert.Equal(t, want, code.Message(), "code %d", code)
	}
}

// TestError_IsTypedNilTarget 验证 errors.Is 遇到 typed-nil 的 *Error 目标时安全返回 false。
func TestError_IsTypedNilTarget(t *testing.T) {
	var typedNil *Error
	err := CodeInvalidParam.Error()

	assert.False(t, errors.Is(err, typedNil), "typed-nil target must not match")
	assert.False(t, errors.Is(errors.New("plain"), typedNil))
}

// isMatcher 模拟只通过自定义 Is 方法表达语义的第三方错误类型。
type isMatcher struct {
	target BizCode
}

func (m isMatcher) Error() string { return "custom is matcher" }

func (m isMatcher) Is(target error) bool {
	te, ok := target.(*Error)
	return ok && te != nil && te.Code() == m.target
}

// TestIsCode_CustomIsFallback 验证 IsCode 在链上存在自定义 Is 时回退到 errors.Is，
// 同时普通错误路径保持零分配。
func TestIsCode_CustomIsFallback(t *testing.T) {
	assert.True(t, IsCode(isMatcher{target: CodeForbidden}, CodeForbidden))
	assert.False(t, IsCode(isMatcher{target: CodeForbidden}, CodeInvalidParam))

	wrapped := fmt.Errorf("layer: %w", isMatcher{target: CodeForbidden})
	assert.True(t, IsCode(wrapped, CodeForbidden))

	joined := errors.Join(CodeInvalidParam.Error(), isMatcher{target: CodeForbidden})
	assert.True(t, IsCode(joined, CodeForbidden))
	assert.False(t, IsCode(joined, CodeExternalError))

	plain := errors.New("plain")
	allocs := testing.AllocsPerRun(200, func() {
		_ = IsCode(plain, CodeForbidden)
	})
	assert.Zero(t, allocs, "ordinary miss path should not allocate")
}

// TestFromDBError_GenericWordsExactMatch 验证泛化词只在整串相等或 ": 关键词" 后缀时命中，
// 避免把普通业务错误误判为 GORM 内置数据库错误。
func TestFromDBError_GenericWordsExactMatch(t *testing.T) {
	unrelated := []string{
		"driver already registered",
		"not implemented by upstream",
		"invalid field name in config",
		"invalid db handle",
		"invalid transaction state",
	}
	for _, msg := range unrelated {
		mapped := FromDBError(errors.New(msg))
		assert.Equal(t, CodeDBError, mapped.Code(), "msg %q should not be treated as a GORM sentinel", msg)
	}

	matched := map[string]BizCode{
		"invalid field":           CodeInvalidField,
		"repo: not implemented":   CodeNotImplemented,
		"db: invalid transaction": CodeInvalidTransaction,
		"schema: invalid db":      CodeInvalidDB,
		"store: registered":       CodeRegistered,
	}
	for msg, want := range matched {
		assert.Equal(t, want, FromDBError(errors.New(msg)).Code(), "msg %q", msg)
	}

	assert.False(t, IsRecordNotFound(errors.New("driver already registered")))
	assert.True(t, IsDuplicatedKey(errors.New("repo: duplicated key not allowed")))
}

// TestError_NilIntegerVerb 验证 nil *Error 的整数动词输出与标准库一致的错误标记。
func TestError_NilIntegerVerb(t *testing.T) {
	var e *Error
	assert.Equal(t, "%!d(*errorx.Error=<nil>)", fmt.Sprintf("%d", e))
}

// TestError_NilReceiverMethods 验证 nil 接收者上的 Error/Is 不 panic。
func TestError_NilReceiverMethods(t *testing.T) {
	var e *Error
	assert.Empty(t, e.Error())
	assert.True(t, e.Is(nil))
	assert.False(t, CodeInvalidParam.Error().Is(nil))
	assert.False(t, e.Is(CodeInvalidParam.Error()))
}

// TestWithMetadata_Empty 验证空元数据返回克隆副本而不是直接返回原对象。
func TestWithMetadata_Empty(t *testing.T) {
	e := CodeInvalidParam.Error()
	clone := e.WithMetadata(nil)
	require.NotNil(t, clone)
	assert.NotSame(t, e, clone)
	assert.Equal(t, e.Msg(), clone.Msg())
	assert.Empty(t, clone.Metadata())
}

// TestFormat_VerboseWithCause 验证 %+v 会打印 cause 文本。
func TestFormat_VerboseWithCause(t *testing.T) {
	e := Wrap(errors.New("boom"), CodeSystemError, "系统故障")
	out := fmt.Sprintf("%+v", e)
	assert.Contains(t, out, "boom")
	assert.Contains(t, out, "error: code = 20000 msg = 系统故障")
}

// TestFromError_TypedNilDirect 验证直接传入 typed-nil *Error 时返回 (nil,false)。
func TestFromError_TypedNilDirect(t *testing.T) {
	var typedNil *Error
	got, ok := FromError(typedNil)
	assert.False(t, ok)
	assert.Nil(t, got)
}

// TestCodes_WrappedPlain 验证纯标准错误包装链没有业务错误码。
func TestCodes_WrappedPlain(t *testing.T) {
	err := fmt.Errorf("layer: %w", errors.New("plain"))
	assert.Empty(t, Codes(err))
}

// TestHTTPStatus_UnknownCode 验证未落入任何分类区间的错误码兜底为 500。
func TestHTTPStatus_UnknownCode(t *testing.T) {
	assert.Equal(t, httpStatusInternalServerError, BizCode(1).HTTPStatus())
	assert.Equal(t, httpStatusBadGateway, BizCode(39999).HTTPStatus())
}

// TestFromDBError_SQLSentinels 验证 sql.ErrTxDone / sql.ErrConnDone 的映射。
func TestFromDBError_SQLSentinels(t *testing.T) {
	assert.Equal(t, CodeInvalidTransaction, FromDBError(sql.ErrTxDone).Code())
	assert.Equal(t, CodeInvalidDB, FromDBError(sql.ErrConnDone).Code())
}

// TestCaptureStack_Empty 验证超出调用深度时返回 nil 而不是空切片。
func TestCaptureStack_Empty(t *testing.T) {
	assert.Nil(t, captureStack(1<<20))
}

// TestError_ErrorWithCause 验证 Error() 拼入 cause 文本。
func TestError_ErrorWithCause(t *testing.T) {
	e := Wrap(errors.New("boom"), CodeDBError, "")
	assert.Equal(t, "error: code = 20001 msg = 数据服务异常, cause = boom", e.Error())
}

// TestFromError_Nil 验证 nil 输入返回 (nil,false)。
func TestFromError_Nil(t *testing.T) {
	got, ok := FromError(nil)
	assert.False(t, ok)
	assert.Nil(t, got)
}

// cyclicError 的 Unwrap 返回自身，模拟异常/恶意的无限错误链。
type cyclicError struct{}

func (cyclicError) Error() string { return "cyclic" }
func (c cyclicError) Unwrap() error {
	return c
}

// TestError_CycleGuards 验证 IsCode/Codes 在循环错误链上不会挂死。
func TestError_CycleGuards(t *testing.T) {
	var cycle error = cyclicError{}

	assert.NotPanics(t, func() {
		assert.False(t, IsCode(cycle, CodeInvalidParam))
	})
	assert.NotPanics(t, func() {
		assert.Empty(t, Codes(cycle))
	})

	// errors.Join 中的循环分支同样被截断，且不会影响正常分支的枚举。
	joined := errors.Join(errors.New("plain"), cycle)
	assert.NotPanics(t, func() {
		assert.Empty(t, Codes(joined))
	})

	// *Error 自引用（异常构造）同样被深度上限截断。
	self := New(CodeSystemError, "self")
	self.data.cause = self
	assert.NotPanics(t, func() {
		assert.False(t, IsCode(self, CodeInvalidParam))
	})
	assert.NotPanics(t, func() {
		assert.Equal(t, []BizCode{CodeSystemError}, Codes(self))
	})
}

// TestError_MsgVariadicIgnoresExtras 固化 msg 变参的语义：只使用第一个参数。
func TestError_MsgVariadicIgnoresExtras(t *testing.T) {
	e := CodeInvalidParam.Error("first", "second")
	assert.Equal(t, "first", e.Msg())

	// msg[0] 为空串时退回默认文案，后续参数仍被忽略。
	e = CodeInvalidParam.Error("", "second")
	assert.Equal(t, CodeInvalidParam.Message(), e.Msg())
	assert.NotEqual(t, "second", e.Msg())

	// FromDBError 的覆盖文案同样只取第一个参数。
	dbErr := FromDBError(errors.New("driver: bad connection"), "first", "second")
	require.NotNil(t, dbErr)
	assert.Equal(t, "first", dbErr.Msg())

	dbErr = FromDBError(errors.New("driver: bad connection"), "", "second")
	require.NotNil(t, dbErr)
	assert.Equal(t, dbErr.Code().Message(), dbErr.Msg())
	assert.NotEqual(t, "second", dbErr.Msg())
}

// TestUnknownServerCode_CapturesStack 验证未知 5xxxx 错误码按服务端错误处理并抓栈。
func TestUnknownServerCode_CapturesStack(t *testing.T) {
	unknown := BizCode(59999)
	assert.Equal(t, httpStatusInternalServerError, unknown.HTTPStatus())
	assert.True(t, unknown.shouldCaptureStack())

	e := New(unknown, "")
	assert.Equal(t, unknown, e.Code())
	assert.NotEmpty(t, e.Stack(), "unknown 5xx code must capture stack")

	// 成功码、客户端错误与业务错误保持不抓栈，避免高频路径上的额外开销。
	assert.False(t, CodeOK.shouldCaptureStack())
	assert.Empty(t, New(CodeOK, "ok").Stack())
	assert.False(t, CodeInvalidParam.shouldCaptureStack())
	assert.False(t, BizCode(40001).shouldCaptureStack())
	assert.False(t, BizCode(10001).shouldCaptureStack())
}

// TestRecover_LogsPanicWhenAutoLogDisabled 验证 panic 日志独立于 SetAutoLog，
// 且 panic 响应路径不会重复记录 5xx 错误日志。
func TestRecover_LogsPanicWhenAutoLogDisabled(t *testing.T) {
	buf := captureSlog(t)
	SetAutoLog(false)
	t.Cleanup(func() { SetAutoLog(true) })

	mock := &mockResponseContext{}
	assert.NotPanics(t, func() {
		defer testRegistry.Recover(mock)
		panic("boom with autolog off")
	})

	assert.True(t, mock.called)
	assert.Equal(t, httpStatusInternalServerError, mock.statusCode)
	assert.Equal(t, CodePanic.Int(), mock.body["code"])
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Contains(t, buf.String(), "recovered panic")
	assert.Contains(t, buf.String(), "系统发生未处理异常")
	assert.Contains(t, buf.String(), "boom with autolog off")
	assert.NotContains(t, buf.String(), "responding with server error",
		"panic path must not double log the 5xx response")
}
