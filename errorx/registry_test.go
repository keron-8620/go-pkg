package errorx

import (
	"bytes"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRegistry_OptionsAndIsolation(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	statuses := map[BizCode]int{CodeInvalidParam: 422}
	messages := map[BizCode]string{CodeInvalidParam: "参数不合法"}

	r := NewRegistry(Options{
		HTTPStatuses:   statuses,
		Messages:       messages,
		Logger:         logger,
		DisableAutoLog: true,
	})

	assert.Same(t, logger, r.Logger())
	assert.False(t, r.AutoLog())
	assert.Equal(t, 422, r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, "参数不合法", r.Message(CodeInvalidParam))

	// Options 中的 map 被复制，调用方后续修改不能影响 Registry。
	statuses[CodeInvalidParam] = httpStatusBadRequest
	messages[CodeInvalidParam] = "被外部修改"
	assert.Equal(t, 422, r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, "参数不合法", r.Message(CodeInvalidParam))

	// 另一个 Registry 完全隔离。
	other := NewRegistry(Options{})
	assert.Equal(t, httpStatusBadRequest, other.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, builtinMessage(CodeInvalidParam), other.Message(CodeInvalidParam))
}

func TestNewRegistry_InvalidEntriesIgnored(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry(Options{
		HTTPStatuses: map[BizCode]int{
			CodeInvalidParam: 600,
			CodeSystemError:  418,
		},
		Messages: map[BizCode]string{
			CodeInvalidParam: "",
			CodeSystemError:  "自定义系统错误",
		},
		Logger: slog.New(slog.NewTextHandler(&buf, nil)),
	})

	assert.Equal(t, builtinHTTPStatus(CodeInvalidParam), r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, 418, r.HTTPStatus(CodeSystemError))
	assert.Equal(t, builtinMessage(CodeInvalidParam), r.Message(CodeInvalidParam))
	assert.Equal(t, "自定义系统错误", r.Message(CodeSystemError))
	assert.Contains(t, buf.String(), "invalid HTTP status ignored")
}

func TestRegistry_DefaultMessageBranches(t *testing.T) {
	r := NewRegistry(Options{Messages: map[BizCode]string{CodeInvalidParam: "自定义参数错误"}})

	// 显式文案优先。
	assert.Equal(t, "显式文案", r.New(CodeInvalidParam, "显式文案").Msg())
	// Registry 自定义文案。
	assert.Equal(t, "自定义参数错误", r.New(CodeInvalidParam, "").Msg())
	// 内置文案。
	assert.Equal(t, builtinMessage(CodeSystemError), r.New(CodeSystemError, "").Msg())
	// 类别兜底。
	assert.Equal(t, "操作失败", r.New(BizCode(49999), "").Msg())
	assert.Equal(t, "依赖服务异常，请稍后重试", r.New(BizCode(39999), "").Msg())
	assert.Equal(t, "内部服务错误", r.New(BizCode(59999), "").Msg())
}

func TestRegistry_RegistrationLifecycle(t *testing.T) {
	r := NewRegistry(Options{})

	r.RegisterHTTPStatus(CodeInvalidParam, 422)
	assert.Equal(t, 422, r.HTTPStatus(CodeInvalidParam))
	r.UnregisterHTTPStatus(CodeInvalidParam)
	assert.Equal(t, httpStatusBadRequest, r.HTTPStatus(CodeInvalidParam))

	r.RegisterHTTPStatuses(map[BizCode]int{
		CodeInvalidParam: 418,
		CodeSystemError:  600, // 非法，忽略
	})
	assert.Equal(t, 418, r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, httpStatusInternalServerError, r.HTTPStatus(CodeSystemError))
	r.ResetHTTPStatuses()
	assert.Equal(t, httpStatusBadRequest, r.HTTPStatus(CodeInvalidParam))

	r.RegisterErrorMessage(CodeInvalidParam, "临时文案")
	assert.Equal(t, "临时文案", r.Message(CodeInvalidParam))
	r.RegisterErrorMessage(CodeInvalidParam, "")
	assert.Equal(t, builtinMessage(CodeInvalidParam), r.Message(CodeInvalidParam))

	r.RegisterErrorMessages(map[BizCode]string{
		CodeInvalidParam: "批量文案",
		CodeSystemError:  "",
	})
	assert.Equal(t, "批量文案", r.Message(CodeInvalidParam))
	assert.Equal(t, builtinMessage(CodeSystemError), r.Message(CodeSystemError))
	r.UnregisterErrorMessage(CodeInvalidParam)
	assert.Equal(t, builtinMessage(CodeInvalidParam), r.Message(CodeInvalidParam))
	r.RegisterErrorMessage(CodeInvalidParam, "再次")
	r.ResetErrorMessages()
	assert.Equal(t, builtinMessage(CodeInvalidParam), r.Message(CodeInvalidParam))
}

func TestRegistry_StatusSnapshotAndStackDecision(t *testing.T) {
	r := NewRegistry(Options{HTTPStatuses: map[BizCode]int{CodeInvalidParam: httpStatusInternalServerError}})
	e := r.New(CodeInvalidParam, "boom")
	require.NotNil(t, e)
	assert.Equal(t, httpStatusInternalServerError, e.HTTPStatus())
	assert.NotEmpty(t, e.Stack(), "自定义映射为 5xx 时也应抓栈")

	// 创建后修改 Registry 不影响已存在错误的状态。
	r.RegisterHTTPStatus(CodeInvalidParam, httpStatusBadRequest)
	assert.Equal(t, httpStatusInternalServerError, e.HTTPStatus())
	assert.Equal(t, httpStatusBadRequest, r.New(CodeInvalidParam, "new").HTTPStatus())
}

func TestRegistry_LoggerAndAutoLog(t *testing.T) {
	r := NewRegistry(Options{DisableAutoLog: true})
	assert.False(t, r.AutoLog())

	r.SetAutoLog(true)
	assert.True(t, r.AutoLog())

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	r.SetLogger(logger)
	assert.Same(t, logger, r.Logger())
	r.logWarn("warn", "k", "v")
	r.logError("error", "k", "v")
	assert.Contains(t, buf.String(), "warn")
	assert.Contains(t, buf.String(), "error")

	r.SetLogger(nil)
	assert.Same(t, slog.Default(), r.Logger())
}

func TestRegistry_ConcurrentRegistration(t *testing.T) {
	r := NewRegistry(Options{})
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			code := BizCode(60000 + n)
			r.RegisterHTTPStatus(code, httpStatusBadRequest+n)
			r.RegisterErrorMessage(code, "m")
			_ = r.HTTPStatus(code)
			_ = r.Message(code)
		}(i)
	}
	wg.Wait()
}

func TestRegistry_FromDBErrorUsesRegistry(t *testing.T) {
	r := NewRegistry(Options{
		HTTPStatuses: map[BizCode]int{CodeDBError: httpStatusServiceUnavailable},
		Messages:     map[BizCode]string{CodeDBError: "数据库暂不可用"},
	})
	e := r.FromDBError(errors.New("dial tcp: refused"))
	require.NotNil(t, e)
	assert.Equal(t, CodeDBError, e.Code())
	assert.Equal(t, httpStatusServiceUnavailable, e.HTTPStatus())
	assert.Equal(t, "数据库暂不可用", e.Msg())
	assert.NotEmpty(t, e.Stack())
}

func TestRegistry_RespondWithErrorUsesRegistry(t *testing.T) {
	var buf bytes.Buffer
	r := NewRegistry(Options{
		Messages: map[BizCode]string{CodeInvalidParam: "自定义参数错误"},
		Logger:   slog.New(slog.NewTextHandler(&buf, nil)),
	})
	mock := &mockResponseContext{}
	r.RespondWithError(mock, r.New(CodeInvalidParam, ""))
	require.True(t, mock.called)
	assert.Equal(t, httpStatusBadRequest, mock.statusCode)
	assert.Equal(t, "自定义参数错误", mock.body["msg"])

	mock = &mockResponseContext{}
	r.RespondWithError(mock, r.New(CodeSystemError, "secret"))
	assert.Equal(t, httpStatusInternalServerError, mock.statusCode)
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Contains(t, buf.String(), "responding with server error")
}

func TestRegistry_ZeroValue(t *testing.T) {
	var r Registry
	r.RegisterHTTPStatus(CodeInvalidParam, 418)
	r.RegisterErrorMessage(CodeInvalidParam, "零值注册")
	assert.Equal(t, 418, r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, "零值注册", r.Message(CodeInvalidParam))
	assert.False(t, r.AutoLog())
	assert.NotNil(t, r.New(CodeInvalidParam, ""))

	var r2 Registry
	r2.RegisterHTTPStatuses(map[BizCode]int{CodeSystemError: 503, CodeDBError: 600})
	var r3 Registry
	r3.RegisterErrorMessages(map[BizCode]string{CodeSystemError: "零值系统", CodeDBError: ""})
	assert.Equal(t, 503, r2.HTTPStatus(CodeSystemError))
	assert.Equal(t, "零值系统", r3.Message(CodeSystemError))
}

func TestRegistry_OptionsMapsAreCopied(t *testing.T) {
	statuses := map[BizCode]int{CodeInvalidParam: 418}
	messages := map[BizCode]string{CodeInvalidParam: "副本"}
	r := NewRegistry(Options{HTTPStatuses: statuses, Messages: messages})
	statuses[CodeInvalidParam] = 422
	messages[CodeInvalidParam] = "外部修改"
	assert.Equal(t, 418, r.HTTPStatus(CodeInvalidParam))
	assert.Equal(t, "副本", r.Message(CodeInvalidParam))
}

func TestFromDBError_CodeOKNormalizesStatus(t *testing.T) {
	r := NewRegistry(Options{})
	err := r.FromDBError(r.New(CodeOK, ""))
	assert.Equal(t, CodeSystemError, err.Code())
	assert.Equal(t, 500, err.HTTPStatus())
}
