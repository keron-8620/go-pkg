package errorx

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestError_MarshalJSON 验证直接 JSON 序列化与 RespondWithError 使用同一套
// 公开/内部文案分离与 5xx 脱敏规则。
func TestError_MarshalJSON(t *testing.T) {
	t.Run("nil pointer marshals to null", func(t *testing.T) {
		var nilErr *Error
		data, err := json.Marshal(nilErr)
		require.NoError(t, err)
		assert.Equal(t, "null", string(data))
	})

	t.Run("5xx redacts msg and details", func(t *testing.T) {
		err := testRegistry.New(CodeDBError, "pq: password authentication failed for user app").
			WithDetails("trace-1")
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, fmt.Sprintf(`"code":%d`, CodeDBError.Int()))
		assert.Contains(t, payload, `"msg":"系统繁忙，请稍后重试"`)
		assert.Contains(t, payload, `"data":null`)
		assert.NotContains(t, payload, "password")
		assert.NotContains(t, payload, "trace-1")
	})

	t.Run("5xx uses PublicMsg", func(t *testing.T) {
		err := testRegistry.New(CodeSystemError, "连接 db-01 失败").
			WithPublicMessage("服务暂时不可用").
			WithDetails("trace-2")
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, `"msg":"服务暂时不可用"`)
		assert.NotContains(t, payload, "连接 db-01 失败")
		assert.NotContains(t, payload, "trace-2")
	})

	t.Run("4xx keeps msg and details", func(t *testing.T) {
		err := testRegistry.New(CodeInvalidParam, "年龄必须大于 0").
			WithDetails(map[string]any{"field": "age"})
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, `"code":1000001`)
		assert.Contains(t, payload, `"msg":"年龄必须大于 0"`)
		assert.Contains(t, payload, `"data":[{"field":"age"}]`)
	})

	t.Run("4xx empty msg falls back to code message", func(t *testing.T) {
		data, marshalErr := json.Marshal(testRegistry.New(CodeInvalidParam, ""))
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, `"msg":"`+testRegistry.Message(CodeInvalidParam)+`"`)
		assert.Contains(t, payload, `"data":null`)
	})

	t.Run("CodeOK misuse is normalized to system error", func(t *testing.T) {
		// CodeOK 不是错误：直接序列化时与 RespondWithError 一致，按 CodeSystemError
		// 输出，绝不返回 code=0；误带的 PublicMsg/Details 同样被丢弃。
		err := testRegistry.New(CodeOK, "not an error").WithPublicMessage("ignored")
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)
		assert.JSONEq(t,
			fmt.Sprintf(`{"code":%d,"msg":"系统繁忙，请稍后重试","data":null}`, CodeSystemError.Int()),
			string(data))
	})

	t.Run("metadata cause and stack are never serialized", func(t *testing.T) {
		err := testRegistry.New(CodeDBError, "boom").
			WithField("secret", "s3cr3t").
			WithCause(fmt.Errorf("underlying: token=abc"))
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.NotContains(t, payload, "s3cr3t")
		assert.NotContains(t, payload, "underlying")
		assert.NotContains(t, payload, "metadata")
		assert.NotContains(t, payload, "stack")
	})

	t.Run("value serialization does not leak", func(t *testing.T) {
		err := testRegistry.New(CodeDBError, "pq: password authentication failed for user app").
			WithDetails("trace-1")

		// MarshalJSON 定义在值接收者上，Error 值与 *Error 一样走脱敏逻辑。
		data, marshalErr := json.Marshal(*err)
		require.NoError(t, marshalErr)
		assert.JSONEq(t, `{"code":2000002,"msg":"系统繁忙，请稍后重试","data":null}`, string(data))
		assert.NotContains(t, string(data), "password")
		assert.NotContains(t, string(data), "trace-1")

		wrapped, marshalErr := json.Marshal(struct{ Err Error }{Err: *err})
		require.NoError(t, marshalErr)
		assert.NotContains(t, string(wrapped), "password")
		assert.NotContains(t, string(wrapped), "trace-1")
	})
}

func TestError_UnmarshalJSON(t *testing.T) {
	t.Run("restores code only", func(t *testing.T) {
		var got Error
		require.NoError(t, json.Unmarshal([]byte(`{"code":2000002,"msg":"client visible","data":{"trace":"x"}}`), &got))
		assert.Equal(t, BizCode(2000002), got.Code())
		assert.Empty(t, got.Msg())
		assert.Empty(t, got.Details())
		assert.Empty(t, got.PublicMsg())
	})

	t.Run("invalid code type", func(t *testing.T) {
		var got Error
		assert.Error(t, json.Unmarshal([]byte(`{"code":"not-an-int"}`), &got))
	})

	t.Run("reuse clears stale internal fields", func(t *testing.T) {
		got := testRegistry.New(CodeInvalidParam, "old").WithDetails("trace")
		require.NoError(t, json.Unmarshal([]byte(`{"code":2000002}`), got))
		assert.Equal(t, BizCode(2000002), got.Code())
		assert.Empty(t, got.Msg())
		assert.Empty(t, got.Details())
	})

	t.Run("rejects non-positive code and keeps receiver unchanged", func(t *testing.T) {
		for _, payload := range []string{`{"code":0}`, `{"code":-1}`, `{"msg":"x"}`} {
			got := testRegistry.New(CodeInvalidParam, "old").WithDetails("trace")
			err := json.Unmarshal([]byte(payload), got)
			require.Error(t, err)
			assert.Equal(t, CodeInvalidParam, got.Code())
			assert.Equal(t, "old", got.Msg())
			assert.Equal(t, []any{"trace"}, got.Details())
		}
	})

	t.Run("custom HTTP status is not round-tripped", func(t *testing.T) {
		reg := NewRegistry(Options{HTTPStatuses: map[BizCode]int{CodeBusinessError: 422}})
		original := reg.New(CodeBusinessError, "biz failed").WithDetails("d")
		require.Equal(t, 422, original.HTTPStatus())

		payload, err := json.Marshal(original)
		require.NoError(t, err)

		var got Error
		require.NoError(t, json.Unmarshal(payload, &got))
		assert.Equal(t, CodeBusinessError, got.Code())
		// 响应体不含 status，解码后的错误按内置映射重算，自定义 422 会退化为 400；
		// 因此解码错误不应直接交给 RespondWithError 写回（见 UnmarshalJSON 文档）。
		assert.Equal(t, 400, got.HTTPStatus())
		assert.Empty(t, got.Msg())
	})

	t.Run("accepts unknown positive code", func(t *testing.T) {
		var got Error
		require.NoError(t, json.Unmarshal([]byte(`{"code":98765}`), &got))
		assert.Equal(t, BizCode(98765), got.Code())
	})

	t.Run("reclassify clears decoded marker on clone only", func(t *testing.T) {
		var decoded Error
		require.NoError(t, json.Unmarshal([]byte(`{"code":1000001}`), &decoded))
		require.True(t, decoded.data.fromJSON)

		got := testRegistry.Reclassify(&decoded, CodeInvalidParam)
		require.NotNil(t, got)
		assert.False(t, got.data.fromJSON)
		assert.True(t, decoded.data.fromJSON, "original decoded error must stay unchanged")
	})

	t.Run("empty msg falls back to builtin or category message", func(t *testing.T) {
		// UnmarshalJSON 只恢复错误码，不会恢复 msg；再次序列化时，已登记码
		// 使用内置文案，未知自定义码按分类兜底，不能返回空 msg。
		for _, tc := range []struct {
			code BizCode
			want string
		}{
			{code: CodeResourceNotFound, want: "请求的资源不存在"},
			{code: 4_500_000, want: "操作失败"},
			{code: 1_999_999, want: "请求参数有误"},
		} {
			var got Error
			require.NoError(t, json.Unmarshal([]byte(fmt.Sprintf(`{"code":%d}`, tc.code)), &got))
			data, err := json.Marshal(&got)
			require.NoError(t, err)
			assert.JSONEq(t,
				fmt.Sprintf(`{"code":%d,"msg":%q,"data":null}`, tc.code, tc.want),
				string(data))
		}
	})
}

// FuzzUnmarshalJSON 保证任意输入都不会 panic；合法响应只恢复正数码值。
func FuzzUnmarshalJSON(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte(`{"code":1000041}`),
		[]byte(`{"code":0}`),
		[]byte(`{"code":-1}`),
		[]byte(`{"code":"x"}`),
		[]byte(`null`),
		[]byte(`{}`),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var e Error
		_ = e.UnmarshalJSON(data)
	})
}

// TestUnmarshalJSON_NilReceiver 验证 nil *Error 反序列化不会 panic，并返回明确错误。
func TestUnmarshalJSON_NilReceiver(t *testing.T) {
	var e *Error
	assert.NotPanics(t, func() {
		err := e.UnmarshalJSON([]byte(`{"code":1000001}`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "nil *Error")
	})
}
