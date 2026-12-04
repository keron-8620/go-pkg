package errorx_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errorx "github.com/keron-8620/go-pkg/errorx"
)

// 本文件是黑盒用例：只通过 import 的公开 API 使用 errorx，不依赖包内实现细节。
// 与包内的白盒用例互补，确保公开接口本身（而不是测试辅助函数）被真正覆盖。

func quietRegistry(t *testing.T) *errorx.Registry {
	t.Helper()
	return errorx.NewRegistry(errorx.Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		DisableAutoLog: true,
	})
}

// captureContext 是 ResponseContext 的测试实现。
type captureContext struct {
	status  int
	body    map[string]any
	aborted bool
}

func (c *captureContext) AbortWithStatusJSON(status int, obj any) {
	// RespondWithError 写回的是公开结构体；测试按真实框架的行为序列化后再断言。
	raw, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	body := make(map[string]any)
	if err := json.Unmarshal(raw, &body); err != nil {
		panic(err)
	}
	c.status, c.body, c.aborted = status, body, true
}

func TestPublicAPI_NewAndImmutableDerivation(t *testing.T) {
	reg := quietRegistry(t)
	e := reg.New(errorx.CodeInvalidParam, "")

	assert.Equal(t, errorx.CodeInvalidParam, e.Code())
	assert.NotEmpty(t, e.Msg())
	assert.Equal(t, http.StatusBadRequest, e.HTTPStatus())
	assert.Empty(t, e.Details())
	assert.Empty(t, e.Metadata())
	assert.Empty(t, e.Stack())

	meta := map[string]any{"request_id": "req-1"}
	withMeta := e.WithField("service", "order").WithMetadata(meta).WithDetails("field", "reason")
	meta["request_id"] = "mutated-after-construction"

	assert.Empty(t, e.Metadata(), "派生错误不能反向修改原错误")
	assert.Equal(t, "req-1", withMeta.Metadata()["request_id"], "WithMetadata 必须复制入参")
	assert.Equal(t, "order", withMeta.Metadata()["service"])
	assert.Equal(t, []any{"field", "reason"}, withMeta.Details())

	clone := errorx.Clone(withMeta)
	clone = clone.WithField("service", "payment")
	assert.Equal(t, "order", withMeta.Metadata()["service"], "Clone 之后继续派生不能影响原错误")
	assert.Equal(t, "payment", clone.Metadata()["service"])
}

func TestPublicAPI_RegistryIsolationAndOptionsCopy(t *testing.T) {
	statuses := map[errorx.BizCode]int{errorx.CodeInvalidParam: http.StatusUnprocessableEntity}
	messages := map[errorx.BizCode]string{errorx.CodeInvalidParam: "参数不合法"}
	r1 := errorx.NewRegistry(errorx.Options{HTTPStatuses: statuses, Messages: messages, DisableAutoLog: true})
	r2 := quietRegistry(t)

	// NewRegistry 复制 Options 的 map：调用方后续修改不能影响 Registry。
	statuses[errorx.CodeInvalidParam] = http.StatusTeapot
	messages[errorx.CodeInvalidParam] = "被篡改"

	assert.Equal(t, http.StatusUnprocessableEntity, r1.HTTPStatus(errorx.CodeInvalidParam))
	assert.Equal(t, http.StatusBadRequest, r2.HTTPStatus(errorx.CodeInvalidParam))
	assert.Equal(t, "参数不合法", r1.Message(errorx.CodeInvalidParam))
	assert.NotEqual(t, "被篡改", r2.Message(errorx.CodeInvalidParam))
	assert.Equal(t, "参数不合法", r1.New(errorx.CodeInvalidParam, "").Msg())

	// 错误在创建时固化 HTTP 状态；之后修改 Registry 只影响新错误。
	existing := r1.New(errorx.CodeInvalidParam, "")
	r1.RegisterHTTPStatus(errorx.CodeInvalidParam, http.StatusTeapot)
	assert.Equal(t, http.StatusUnprocessableEntity, existing.HTTPStatus())
	assert.Equal(t, http.StatusTeapot, r1.New(errorx.CodeInvalidParam, "").HTTPStatus())
	assert.Equal(t, http.StatusBadRequest, r2.New(errorx.CodeInvalidParam, "").HTTPStatus())
}

func TestPublicAPI_StatusCodeContract(t *testing.T) {
	reg := quietRegistry(t)
	defer reg.ResetHTTPStatuses()

	// 错误响应只接受 400–599：2xx/3xx 会让客户端误判成功，必须被拒绝。
	for _, status := range []int{200, 201, 204, 205, 302, 304, 399} {
		reg.RegisterHTTPStatus(errorx.CodeInvalidParam, status)
		assert.Equal(t, http.StatusBadRequest, reg.HTTPStatus(errorx.CodeInvalidParam), "status %d must be rejected", status)
	}
	// 构造 Options 时同样校验。
	ignored := errorx.NewRegistry(errorx.Options{
		HTTPStatuses:   map[errorx.BizCode]int{errorx.CodeInvalidParam: http.StatusCreated},
		DisableAutoLog: true,
	})
	assert.Equal(t, http.StatusBadRequest, ignored.HTTPStatus(errorx.CodeInvalidParam))

	reg.RegisterHTTPStatus(errorx.CodeInvalidParam, http.StatusUnprocessableEntity)
	assert.Equal(t, http.StatusUnprocessableEntity, reg.HTTPStatus(errorx.CodeInvalidParam))
}

func TestPublicAPI_JSONRedaction(t *testing.T) {
	reg := quietRegistry(t)

	sensitive := reg.New(errorx.CodeDBError, "sql: select secret from tokens").
		WithMetadata(map[string]any{"dsn": "postgres://secret"}).
		WithCause(errors.New("dial tcp 10.0.0.1:5432: refused"))
	raw, err := json.Marshal(sensitive)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, float64(errorx.CodeDBError.Int()), body["code"])
	assert.Equal(t, "系统繁忙，请稍后重试", body["msg"])
	assert.Nil(t, body["data"])
	assert.NotContains(t, string(raw), "secret")
	assert.NotContains(t, string(raw), "10.0.0.1")
	assert.NotContains(t, string(raw), "metadata")

	nonSensitive := reg.New(errorx.CodeInvalidParam, "用户名不能为空").WithDetails("username")
	raw, err = json.Marshal(nonSensitive)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, "用户名不能为空", body["msg"])
	assert.Equal(t, []any{"username"}, body["data"])

	// CodeOK 不是错误，直接序列化时按服务端错误输出，不能返回 code=0/200。
	raw, err = json.Marshal(reg.New(errorx.CodeOK, ""))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Equal(t, float64(errorx.CodeSystemError.Int()), body["code"])

	// 反序列化只恢复 code；nil 接收者返回明确错误而不是静默成功。
	var got errorx.Error
	require.NoError(t, json.Unmarshal([]byte(`{"code":10001,"msg":"客户端伪造","data":["x"]}`), &got))
	assert.Equal(t, errorx.CodeInvalidParam, got.Code())
	assert.Empty(t, got.Msg())
	assert.Nil(t, got.Details())

	var nilErr *errorx.Error
	assert.NotPanics(t, func() {
		assert.Error(t, nilErr.UnmarshalJSON([]byte(`{"code":10001}`)))
	})
	raw, err = json.Marshal(nilErr)
	require.NoError(t, err)
	assert.Equal(t, "null", string(raw))
}

func TestPublicAPI_UnmarshalJSONValidation(t *testing.T) {
	var e errorx.Error
	for _, payload := range []string{`{"code":0}`, `{"code":-1}`, `{}`} {
		require.Error(t, e.UnmarshalJSON([]byte(payload)))
		assert.Equal(t, errorx.CodeOK, e.Code())
	}
	// 未知正数码按原样恢复，便于跨服务透传自定义错误码。
	require.NoError(t, e.UnmarshalJSON([]byte(`{"code":98765}`)))
	assert.Equal(t, errorx.BizCode(98765), e.Code())
}

func TestPublicAPI_FromDBErrorTypedNil(t *testing.T) {
	reg := quietRegistry(t)
	var e *errorx.Error
	assert.Nil(t, reg.FromDBError(e))
	assert.Nil(t, reg.FromDBError(e, "ignored"))
}

func TestPublicAPI_RespondWithError(t *testing.T) {
	reg := quietRegistry(t)
	ctx := &captureContext{}

	reg.RespondWithError(ctx, reg.New(errorx.CodeDBError, "sql secret"))
	assert.True(t, ctx.aborted)
	assert.Equal(t, http.StatusInternalServerError, ctx.status)
	assert.Equal(t, "系统繁忙，请稍后重试", ctx.body["msg"])
	assert.Nil(t, ctx.body["data"])

	ctx = &captureContext{}
	reg.RespondWithError(ctx, fmt.Errorf("plain error: %w", errors.New("boom")))
	assert.Equal(t, http.StatusInternalServerError, ctx.status)
	assert.Equal(t, float64(errorx.CodeSystemError.Int()), ctx.body["code"])
}

func TestPublicAPI_Recover(t *testing.T) {
	reg := quietRegistry(t)
	ctx := &captureContext{}

	assert.NotPanics(t, func() {
		defer reg.Recover(ctx)
		panic("boom")
	})
	assert.Equal(t, http.StatusInternalServerError, ctx.status)
	assert.Equal(t, float64(errorx.CodePanic.Int()), ctx.body["code"])
	assert.Equal(t, "系统繁忙，请稍后重试", ctx.body["msg"])

	// filter 返回 false 时保持原 panic 继续向上传播。
	assert.Panics(t, func() {
		defer reg.RecoverWithFilter(&captureContext{}, func(any) bool { return false })
		panic("keep propagating")
	})

	// nil ResponseContext 不能把 panic 变成二次 panic。
	assert.NotPanics(t, func() {
		defer reg.Recover(nil)
		panic("no response context")
	})
}

// customCoder 模拟数据层自定义错误码。
type customCoder struct{}

func (customCoder) Error() string           { return "duplicated" }
func (customCoder) BizCode() errorx.BizCode { return errorx.CodeDuplicatedKey }

func TestPublicAPI_FromDBError(t *testing.T) {
	reg := quietRegistry(t)

	assert.Equal(t, errorx.CodeDuplicatedKey, reg.FromDBError(customCoder{}).Code())
	assert.Equal(t, errorx.CodeRecordNotFound, reg.FromDBError(errors.New("record not found")).Code())
	assert.Equal(t, errorx.CodeDBError, reg.FromDBError(errors.New("unknown driver failure")).Code())

	inner := reg.New(errorx.CodeResourceNotFound, "资源不存在")
	wrapped := fmt.Errorf("order repo: %w", inner)
	got := reg.FromDBError(wrapped)
	assert.Equal(t, errorx.CodeResourceNotFound, got.Code())
	assert.Equal(t, "资源不存在", got.Msg(), "FromDBError 不能丢失原始错误码与文案")

	var target *errorx.Error
	require.True(t, errors.As(got, &target))
	assert.Equal(t, errorx.CodeResourceNotFound, target.Code())
	assert.True(t, errors.Is(got, reg.New(errorx.CodeResourceNotFound, "")), "Is 按错误码匹配")
}

func TestPublicAPI_ConcurrentUse(t *testing.T) {
	reg := quietRegistry(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				code := errorx.BizCode(40000 + n)
				reg.RegisterHTTPStatus(code, http.StatusBadRequest+n)
				e := reg.New(errorx.CodeInvalidParam, "").WithField("worker", n)
				_ = e.HTTPStatus()
				_ = reg.Message(errorx.CodeInvalidParam)
				_ = reg.HTTPStatus(code)
			}
		}(i)
	}
	wg.Wait()
}

// TestPublicAPI_DeepCopyClonesCollectionKeys 验证容器的 map key 也被深拷贝：
// key 为指针时不能与调用方共享，否则修改 key 指向的数据会同时影响错误内部状态。
func TestPublicAPI_DeepCopyClonesCollectionKeys(t *testing.T) {
	reg := quietRegistry(t)
	key := 7
	detail := map[*int]string{&key: "value"}
	e := reg.New(errorx.CodeInvalidParam, "").WithDetails(detail)

	copied, ok := e.Details()[0].(map[*int]string)
	require.True(t, ok)
	var copiedKey *int
	for k := range copied {
		copiedKey = k
	}
	require.NotNil(t, copiedKey)
	assert.NotSame(t, &key, copiedKey)
	assert.Equal(t, "value", copied[copiedKey])
}

// typedResponseContext 验证自定义 ResponseContext 能按公开类型 errorx.ErrorResponse
// 读取响应体字段，而不需要猜测内部结构。
type typedResponseContext struct {
	status int
	body   errorx.ErrorResponse
	ok     bool
}

func (c *typedResponseContext) AbortWithStatusJSON(status int, obj any) {
	body, ok := obj.(errorx.ErrorResponse)
	c.status, c.body, c.ok = status, body, ok
}

func TestRespondWithError_ExportedResponseType(t *testing.T) {
	reg := quietRegistry(t)
	ctx := &typedResponseContext{}

	reg.RespondWithError(ctx, reg.New(errorx.CodeInvalidParam, "参数不合法"))

	require.True(t, ctx.ok)
	assert.Equal(t, http.StatusBadRequest, ctx.status)
	assert.Equal(t, errorx.CodeInvalidParam.Int(), ctx.body.Code)
	assert.Equal(t, "参数不合法", ctx.body.Msg)
	assert.Nil(t, ctx.body.Data)
}
