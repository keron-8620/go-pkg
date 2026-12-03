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
		err := New(CodeDBError, "pq: password authentication failed for user app").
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
		err := New(CodeSystemError, "连接 db-01 失败").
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
		err := New(CodeInvalidParam, "年龄必须大于 0").
			WithDetails(map[string]any{"field": "age"})
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, `"code":10001`)
		assert.Contains(t, payload, `"msg":"年龄必须大于 0"`)
		assert.Contains(t, payload, `"data":[{"field":"age"}]`)
	})

	t.Run("4xx empty msg falls back to code message", func(t *testing.T) {
		data, marshalErr := json.Marshal(New(CodeInvalidParam, ""))
		require.NoError(t, marshalErr)

		payload := string(data)
		assert.Contains(t, payload, `"msg":"`+CodeInvalidParam.Message()+`"`)
		assert.Contains(t, payload, `"data":null`)
	})

	t.Run("CodeOK misuse is normalized to system error", func(t *testing.T) {
		// CodeOK 不是错误：直接序列化时与 RespondWithError 一致，按 CodeSystemError
		// 输出，绝不返回 code=0；误带的 PublicMsg/Details 同样被丢弃。
		err := New(CodeOK, "not an error").WithPublicMessage("ignored")
		data, marshalErr := json.Marshal(err)
		require.NoError(t, marshalErr)
		assert.JSONEq(t,
			fmt.Sprintf(`{"code":%d,"msg":"系统繁忙，请稍后重试","data":null}`, CodeSystemError.Int()),
			string(data))
	})

	t.Run("metadata cause and stack are never serialized", func(t *testing.T) {
		err := New(CodeDBError, "boom").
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
		err := New(CodeDBError, "pq: password authentication failed for user app").
			WithDetails("trace-1")

		// MarshalJSON 定义在值接收者上，Error 值与 *Error 一样走脱敏逻辑。
		data, marshalErr := json.Marshal(*err)
		require.NoError(t, marshalErr)
		assert.JSONEq(t, `{"code":20001,"msg":"系统繁忙，请稍后重试","data":null}`, string(data))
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
		require.NoError(t, json.Unmarshal([]byte(`{"code":20001,"msg":"client visible","data":{"trace":"x"}}`), &got))
		assert.Equal(t, BizCode(20001), got.Code())
		assert.Empty(t, got.Msg())
		assert.Empty(t, got.Details())
		assert.Empty(t, got.PublicMsg())
	})

	t.Run("invalid code type", func(t *testing.T) {
		var got Error
		assert.Error(t, json.Unmarshal([]byte(`{"code":"not-an-int"}`), &got))
	})

	t.Run("reuse clears stale internal fields", func(t *testing.T) {
		got := New(CodeInvalidParam, "old").WithDetails("trace")
		require.NoError(t, json.Unmarshal([]byte(`{"code":20001}`), got))
		assert.Equal(t, BizCode(20001), got.Code())
		assert.Empty(t, got.Msg())
		assert.Empty(t, got.Details())
	})

	t.Run("missing code leaves zero value", func(t *testing.T) {
		var got Error
		require.NoError(t, json.Unmarshal([]byte(`{"msg":"x"}`), &got))
		assert.Equal(t, CodeOK, got.Code())
	})
}
