package errorx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestError_NewAndErrorf(t *testing.T) {
	err1 := testRegistry.New(CodeInvalidParam, "")
	assert.Equal(t, CodeInvalidParam, err1.Code())
	assert.Equal(t, "参数校验失败", err1.Msg())
	assert.Equal(t, "error: code = 1000001 msg = 参数校验失败", err1.Error())

	err2 := testRegistry.Errorf(CodeResourceNotFound, "用户 %d 未找到", 1001)
	assert.Equal(t, CodeResourceNotFound, err2.Code())
	assert.Equal(t, "用户 1001 未找到", err2.Msg())
	assert.Nil(t, err2.Unwrap())
}

func TestError_WrapAndUnwrap(t *testing.T) {
	assert.Nil(t, testRegistry.Wrap(nil, CodeSystemError, "db fail"))
	assert.Nil(t, testRegistry.Wrapf(nil, CodeSystemError, "db fail: %s", "timeout"))

	baseErr := errors.New("connection reset by peer")
	wrapped := testRegistry.Wrap(baseErr, CodeDBError, "查询数据库失败")
	assert.NotNil(t, wrapped)
	assert.Equal(t, CodeDBError, wrapped.Code())
	assert.Equal(t, "查询数据库失败", wrapped.Msg())
	assert.NotNil(t, wrapped.Unwrap())
	assert.True(t, errors.Is(wrapped, baseErr))

	wrappedf := testRegistry.Wrapf(baseErr, CodeTimeout, "请求 %s 超时", "redis")
	assert.Equal(t, CodeTimeout, wrappedf.Code())
	assert.Equal(t, "请求 redis 超时", wrappedf.Msg())
}

func TestError_CloneAndImmutability(t *testing.T) {
	original := testRegistry.New(CodeInvalidParam, "参数错误")

	withField := original.WithField("field", "username")
	assert.NotSame(t, original, withField)
	assert.Empty(t, original.Metadata())
	assert.Equal(t, "username", withField.Metadata()["field"])

	withMeta := original.WithMetadata(map[string]any{"trace_id": "123456"})
	assert.NotSame(t, original, withMeta)
	assert.Equal(t, "123456", withMeta.Metadata()["trace_id"])

	withDetails := original.WithDetails("detail1", 2)
	assert.NotSame(t, original, withDetails)
	assert.Empty(t, original.Details())
	assert.Len(t, withDetails.Details(), 2)

	causeErr := errors.New("underlying")
	withCause := original.WithCause(causeErr)
	assert.NotSame(t, original, withCause)
	assert.Nil(t, original.Unwrap())
	assert.NotNil(t, withCause.Unwrap())

	// nil receiver 测试
	var nilErr *Error
	assert.Nil(t, Clone(nilErr))
	assert.Nil(t, nilErr.WithField("a", 1))
	assert.Nil(t, nilErr.WithMetadata(nil))
	assert.Nil(t, nilErr.WithDetails(1))
	assert.Nil(t, nilErr.WithCause(errors.New("x")))
	assert.Nil(t, nilErr.WithStack())
	assert.Empty(t, nilErr.Stack())
	assert.Nil(t, nilErr.Metadata())
	assert.Empty(t, nilErr.Error())
	assert.Nil(t, nilErr.Unwrap())
	assert.True(t, nilErr.Is(nil))
}

func TestError_Concurrency(t *testing.T) {
	sentinel := testRegistry.New(CodeSystemError, "全局系统错误")
	var wg sync.WaitGroup

	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			e := sentinel.WithField("index", idx).WithDetails(fmt.Sprintf("detail-%d", idx))
			if got := e.Metadata()["index"]; got != idx {
				t.Errorf("metadata index = %v, want %d", got, idx)
			}
			found := false
			for _, d := range e.Details() {
				if d == fmt.Sprintf("detail-%d", idx) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("details = %v, want to contain detail-%d", e.Details(), idx)
			}
		}(i)
	}

	wg.Wait()
	assert.Empty(t, sentinel.Metadata())
	assert.Empty(t, sentinel.Details())
}

func TestError_Format(t *testing.T) {
	err := testRegistry.New(CodeInvalidParam, "参数错误").
		WithDetails("field 'age' invalid").
		WithField("req_id", "req-1")

	assert.Equal(t, "error: code = 1000001 msg = 参数错误", fmt.Sprintf("%s", err))
	assert.Equal(t, "\"error: code = 1000001 msg = 参数错误\"", fmt.Sprintf("%q", err))

	verbose := fmt.Sprintf("%+v", err)
	assert.Contains(t, verbose, "error: code = 1000001 msg = 参数错误")
	assert.Contains(t, verbose, "details: [field 'age' invalid]")
	assert.Contains(t, verbose, "metadata: map[req_id:req-1]")

	// 整数动词输出业务错误码
	assert.Equal(t, "1000001", fmt.Sprintf("%d", err))
	assert.Equal(t, "f4241", fmt.Sprintf("%x", err))
	assert.Equal(t, "F4241", fmt.Sprintf("%X", err))
	assert.Equal(t, "3641101", fmt.Sprintf("%o", err))
	assert.Equal(t, "11110100001001000001", fmt.Sprintf("%b", err))
	assert.Equal(t, "0o3641101", fmt.Sprintf("%O", err))

	// 未知动词保持稳定的 fmt 错误标记
	unsupportedVerb := fmt.Sprintf("%t", err)
	assert.Contains(t, unsupportedVerb, "%!t(errorx.Error=")
}

func TestError_LogValue(t *testing.T) {
	cause := errors.New("io error")
	err := testRegistry.Wrap(cause, CodeDBError, "db failed").
		WithField("table", "users").
		WithDetails("query timeout")

	val := err.LogValue()
	assert.Equal(t, slog.KindGroup, val.Kind())

	var causeText, stackText string
	var dataLen int
	for _, a := range val.Group() {
		switch a.Key {
		case "cause":
			causeText = a.Value.String()
		case "stack":
			stackText = a.Value.String()
		case "data":
			if data, ok := a.Value.Any().([]any); ok {
				dataLen = len(data)
			}
		}
	}
	assert.Equal(t, "io error", causeText)
	assert.Contains(t, stackText, "error_test.go")
	assert.NotContains(t, stackText, "io error", "stack 属性不应重复包含 cause 的消息文本")
	assert.Equal(t, 1, dataLen)

	// nil error
	var nilErr *Error
	assert.Equal(t, slog.Value{}, nilErr.LogValue())
}

func TestError_FromErrorAndIsCode(t *testing.T) {
	e := testRegistry.New(CodeResourceNotFound, "")

	from, ok := FromError(e)
	assert.True(t, ok)
	assert.Equal(t, CodeResourceNotFound, from.Code())

	assert.True(t, IsCode(e, CodeResourceNotFound))
	assert.False(t, IsCode(e, CodeInvalidParam))

	// wrap 后也能被识别
	wrapped := fmt.Errorf("wrapped: %w", e)
	fromWrapped, ok := FromError(wrapped)
	assert.True(t, ok)
	assert.Equal(t, CodeResourceNotFound, fromWrapped.Code())
	assert.True(t, IsCode(wrapped, CodeResourceNotFound))

	// 普通 error
	stdErr := errors.New("pure standard error")
	_, ok = FromError(stdErr)
	assert.False(t, ok)
	assert.False(t, IsCode(stdErr, CodeSystemError))
	assert.False(t, IsCode(nil, CodeOK))
}

func TestError_StackTracing(t *testing.T) {
	// 1. 服务端系统级错误 (2xxxxxx) 默认自动捕获堆栈
	serverErr := testRegistry.New(CodeSystemError, "系统故障")
	assert.NotEmpty(t, serverErr.Stack())
	assert.Contains(t, serverErr.Stack(), "error_test.go")
	assert.Nil(t, serverErr.Unwrap())
	assert.Equal(t, "error: code = 2000001 msg = 系统故障", serverErr.Error())

	// Format %+v 包含堆栈
	formattedServerErr := fmt.Sprintf("%+v", serverErr)
	assert.Contains(t, formattedServerErr, "error: code = 2000001 msg = 系统故障")
	assert.Contains(t, formattedServerErr, "error_test.go")

	// LogValue 包含 stack，但无冗余 cause
	val := serverErr.LogValue()
	assert.Equal(t, slog.KindGroup, val.Kind())
	attrs := val.Group()
	var hasStack, hasCause bool
	for _, a := range attrs {
		if a.Key == "stack" {
			hasStack = true
		}
		if a.Key == "cause" {
			hasCause = true
		}
	}
	assert.True(t, hasStack)
	assert.False(t, hasCause)

	// 2. 客户端错误默认不捕获堆栈以保持高性能
	clientErr := testRegistry.New(CodeInvalidParam, "参数错误")
	assert.Empty(t, clientErr.Stack())

	// 3. 显式 WithStack 增强（保护性克隆，不可变）
	stacked := clientErr.WithStack()
	assert.NotSame(t, clientErr, stacked)
	assert.Empty(t, clientErr.Stack())
	assert.NotEmpty(t, stacked.Stack())
	assert.Contains(t, stacked.Stack(), "error_test.go")

	// 已有 cause 的错误调用 WithStack
	underlying := errors.New("underlying io issue")
	wrapped := testRegistry.Wrap(underlying, CodeExternalError, "依赖故障")
	assert.NotEmpty(t, wrapped.Stack())
	assert.Contains(t, wrapped.Stack(), "error_test.go")
	assert.NotContains(t, wrapped.Stack(), "underlying io issue", "Stack 只应包含栈帧，不包含错误消息")
	assert.NotContains(t, wrapped.Stack(), "error.go:", "栈顶帧不应是 errorx 内部构造函数")
	stackedWrapped := wrapped.WithStack()
	assert.NotEmpty(t, stackedWrapped.Stack())

	// 1xxxxxx 客户端错误包裹 cause 时默认不抓栈
	clientWrapped := testRegistry.Wrap(errors.New("bad input"), CodeInvalidParam, "")
	assert.Empty(t, clientWrapped.Stack())

	// 4. 显式构造函数 NewWithStack 与 ErrorfWithStack
	explicitStackErr := testRegistry.NewWithStack(CodeInvalidParam, "显式记录堆栈")
	assert.NotEmpty(t, explicitStackErr.Stack())
	assert.Contains(t, explicitStackErr.Stack(), "error_test.go")

	explicitFormatStackErr := testRegistry.ErrorfWithStack(CodeForbidden, "无权访问 %s", "/admin")
	assert.NotEmpty(t, explicitFormatStackErr.Stack())
	assert.Equal(t, "无权访问 /admin", explicitFormatStackErr.Msg())

	// 5. BizCode 扩展方法构建
	bizServerErr := testRegistry.New(CodeSystemError, "系统服务异常")
	assert.NotEmpty(t, bizServerErr.Stack())

	bizClientErr := testRegistry.New(CodeInvalidParam, "普通参数错误")
	assert.Empty(t, bizClientErr.Stack())

	bizStackErr := testRegistry.NewWithStack(CodeInvalidParam, "带堆栈参数错误")
	assert.NotEmpty(t, bizStackErr.Stack())

	bizFormatStackErr := testRegistry.ErrorfWithStack(CodeInvalidParam, "字段 %s 无效", "age")
	assert.NotEmpty(t, bizFormatStackErr.Stack())
	assert.Equal(t, "字段 age 无效", bizFormatStackErr.Msg())
}

func TestError_StackTopFrameIsCaller(t *testing.T) {
	err := testRegistry.Wrap(errors.New("db down"), CodeDBError, "查询失败")
	stack := err.Stack()
	lines := strings.Split(stack, "\n")
	if assert.GreaterOrEqual(t, len(lines), 2) {
		// 第一行是函数名，第二行是 "文件:行号"；栈顶必须是本测试函数而非 errorx 内部
		assert.Contains(t, lines[1], "error_test.go")
		assert.NotContains(t, lines[1], "errorx/error.go")
	}
	assert.Contains(t, err.WithStack().Stack(), "error_test.go")

	// ErrorfWithStack 的栈顶同样应指向调用方，而不是 Registry.ErrorfWithStack 内部帧
	efs := testRegistry.ErrorfWithStack(CodeSystemError, "db down %d", 1)
	efsLines := strings.Split(efs.Stack(), "\n")
	if assert.GreaterOrEqual(t, len(efsLines), 2) {
		assert.Contains(t, efsLines[1], "error_test.go")
		assert.NotContains(t, efsLines[1], "errorx/error.go")
	}
}

func TestFromError_TypedNil(t *testing.T) {
	var nilErr *Error
	var err error = nilErr

	got, ok := FromError(err)
	assert.False(t, ok)
	assert.Nil(t, got)
	assert.False(t, IsCode(err, CodeInvalidParam))
	assert.NotPanics(t, func() { IsCode(err, CodeInvalidParam) })
	assert.Empty(t, Codes(err))
}

func TestError_Codes(t *testing.T) {
	e1 := testRegistry.New(CodeInvalidParam, "")
	e2 := testRegistry.New(CodeSystemError, "")

	joined := errors.Join(e1, e2)
	assert.Equal(t, []BizCode{CodeInvalidParam, CodeSystemError}, Codes(joined))
	assert.True(t, IsCode(joined, CodeSystemError))
	assert.True(t, IsCode(fmt.Errorf("outer: %w", joined), CodeInvalidParam))

	// 同码去重
	assert.Equal(t, []BizCode{CodeInvalidParam}, Codes(fmt.Errorf("%w|%w", e1, e1)))

	// 无 *Error 的普通错误链
	assert.Empty(t, Codes(errors.New("plain")))
	assert.Nil(t, Codes(nil))
}

func TestError_JSONTags(t *testing.T) {
	err := testRegistry.New(CodeInvalidParam, "参数错误").WithDetails("field age invalid")
	data, marshalErr := json.Marshal(err)
	assert.NoError(t, marshalErr)

	payload := string(data)
	assert.Contains(t, payload, `"code":1000001`)
	assert.Contains(t, payload, `"msg":"参数错误"`)
	assert.Contains(t, payload, `"data":["field age invalid"]`)
	assert.NotContains(t, payload, `"details"`)
}
