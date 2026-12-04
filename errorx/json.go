package errorx

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrorResponse 是 Error / *Error 直接 JSON 序列化与 RespondWithError 共用的
// 响应体结构，保证两条写回路径的 {code,msg,data} 字段完全一致。
//
// 它是公开类型：自定义 ResponseContext 适配器可以按 errorx.ErrorResponse 做类型
// 断言并读取字段，也可以直接交给框架序列化；字段布局属于稳定的响应契约。
type ErrorResponse struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

// MarshalJSON 让 *Error 直接 json.Marshal（例如 c.JSON(status, err)）时
// 也遵循与 RespondWithError 相同的公开/内部文案分离与敏感错误脱敏规则：
//   - msg 优先使用 PublicMsg()；未设置时敏感错误使用固定安全文案，非敏感错误使用 Msg()；
//   - 敏感错误的 data 恒为 null，不返回 Details()；
//   - 永不输出 metadata、cause 与调用栈；
//   - 误用 CodeOK（成功码）时与 RespondWithError 一致，按 CodeSystemError 输出，
//     不会返回 code=0；为保证序列化无副作用，本方法不额外记录日志。
//
// 方法定义在值接收者上，因此 *Error 与 Error 值都经过同一套脱敏逻辑；nil *Error
// 由 encoding/json 直接编码为 null。值为零值（CodeOK）时同样按 CodeSystemError 输出。
func (e Error) MarshalJSON() ([]byte, error) {
	if e.core().code == CodeOK {
		// CodeOK 不是错误：直接序列化时与 RespondWithError 一样按服务端错误输出，
		// 避免调用方把误用的 CodeOK 当成成功响应发出去。此处的临时错误不带
		// PublicMsg/Details，与 systemErrorNoStack 的响应体一致。
		e = Error{data: &errorData{code: CodeSystemError}}
	}
	d := e.core()
	return json.Marshal(ErrorResponse{
		Code: d.code.Int(),
		Msg:  responseMessage(&e),
		Data: responseData(&e),
	})
}

// UnmarshalJSON 从 {code,msg,data} 响应体中恢复业务错误码。
// Msg/Details/PublicMsg 属于内部诊断信息，不会从客户端可见的响应体反序列化；
// 如需读取完整响应，请使用独立的 DTO。
//
// 只接受正数码值：CodeOK（0）、负数与缺失 code 都表示这不是一个错误响应，
// 返回错误且不修改接收者；未知正数码按原样恢复，便于跨服务透传自定义错误码。
//
// 注意：解码得到的错误只保留 code，HTTPStatus 会按内置映射重新计算（创建时按
// Registry 映射固化的自定义状态不会随响应体传输），Msg 也为空。因此不要
// 把解码得到的错误直接传给 RespondWithError 写回，除非确实希望按内置映射重新渲染；
// 该类错误携带内部标记，RespondWithError 会记录一条 Warn 日志提示这一误用。
//
// nil 接收者返回错误：json.Unmarshal 对 nil *Error 会直接报 InvalidUnmarshalError，
// 不会走到这里；直接调用时返回错误可尽早暴露“未分配指针”的编程错误。
func (e *Error) UnmarshalJSON(data []byte) error {
	if e == nil {
		return errors.New("errorx: UnmarshalJSON called on nil *Error")
	}
	var payload struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}
	if payload.Code <= 0 {
		return fmt.Errorf("errorx: invalid biz code %d", payload.Code)
	}
	// 反序列化按值替换，避免复用旧实例时残留内部诊断字段。
	*e = Error{data: &errorData{code: BizCode(payload.Code), fromJSON: true}}
	return nil
}
