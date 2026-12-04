package errorx

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
)

// ResponseContext 抽象 Web 框架的响应上下文（例如 Gin 的 *gin.Context）。
type ResponseContext interface {
	AbortWithStatusJSON(code int, jsonObj any)
}

// publicServerErrorMessage 是敏感错误的固定安全兜底文案。
// 不使用错误码的内置文案：错误码文案面向日志/诊断，可能包含
// “缺少where条件”等内部细节；调用方可按需通过 WithPublicMessage 覆盖。
const publicServerErrorMessage = "系统繁忙，请稍后重试"

// RespondWithError 将 err 统一转换为 {code,msg,data} 响应体并写回客户端。
//
// 非 *Error 的普通错误会被包装为 CodeSystemError，但不会在包内部抓取调用栈
// （包内抓栈只会得到 http.go 的帧，对排障没有价值；原始错误仍作为 cause 记录）。
// context.Canceled 与 context.DeadlineExceeded 会分别映射为 CodeCanceled（499）
// 与 CodeDeadlineExceeded（504）。
//
// 响应体的 msg 遵循“公开/内部文案分离”：
//   - 优先使用 (*Error).PublicMsg()（通过 WithPublicMessage 设置）；
//   - 未设置时，敏感错误（2xxxx、3xxxx、未知码、最终映射为 5xx 的错误）使用
//     固定安全文案，避免把 Msg 或错误码内置文案中的 SQL、下游地址、ORM 使用
//     细节等泄漏给客户端；即使自定义映射为 4xx 也不会泄漏；
//   - 非敏感错误（通常是 4xx 客户端/业务错误）使用 Msg。
//
// 敏感错误不会返回 Details（data 恒为 null），避免内部明细泄漏；完整信息仍会
// 通过日志记录。当响应状态码为 5xx 且自动日志开启时，会通过当前 logger
// 记录一次错误日志（含 code、msg、cause、details 与调用栈）。
//
// 非敏感错误的 Details 会原样写入 data 字段，调用方必须保证其中的值可被
// encoding/json 序列化（不要放入 func/channel 等无法序列化的类型），否则具体
// Web 框架在渲染响应时可能报错或 panic。
func (r *Registry) RespondWithError(c ResponseContext, err error) {
	r.respondWithError(c, err, true)
}

// respondWithError 是 RespondWithError 的实现；logResponse 控制是否额外记录
// “responding with server error”日志（panic 恢复路径已单独记录 panic 现场，
// 不需要重复记录）。
func (r *Registry) respondWithError(c ResponseContext, err error, logResponse bool) {
	if err == nil {
		return
	}
	if c == nil {
		// 无法写回响应时不能静默丢弃错误，至少留下日志。
		r.logError("errorx: RespondWithError called with nil response context",
			slog.Any("error", err),
		)
		return
	}

	rErr, ok := FromError(err)
	if !ok {
		if ctxErr, ctxOK := r.contextErrorNoStack(err); ctxOK {
			rErr = ctxErr
		} else {
			rErr = r.systemErrorNoStack(err)
		}
	}
	if rErr.core().code == CodeOK {
		// CodeOK 不是错误：如果误用它响应，按服务端错误处理，绝不能返回 200/code=0。
		r.logWarn("errorx: RespondWithError called with CodeOK; falling back to CodeSystemError")
		rErr = r.systemErrorNoStack(err)
	}

	status := rErr.HTTPStatus()
	if logResponse && r.AutoLog() && status >= httpStatusInternalServerError {
		r.logError("errorx: responding with server error",
			slog.Int("status", status),
			slog.Any("error", rErr),
		)
	}

	resp := ErrorResponse{
		Code: rErr.core().code.Int(),
		Msg:  responseMessage(rErr),
		Data: responseData(rErr),
	}

	c.AbortWithStatusJSON(status, resp)
}

// systemErrorNoStack 构造一个不抓栈的 CodeSystemError，并挂载原始 cause。
// 用于 RespondWithError：普通错误没有 errorx 栈，包内抓栈只会指向 http.go。
func (r *Registry) systemErrorNoStack(cause error) *Error {
	rErr := r.newErrorNoStack(CodeSystemError, "")
	rErr.data.cause = cause
	return rErr
}

// contextErrorNoStack 将标准 context 错误映射为对应的业务错误码，且不抓栈。
// 这种映射用于 RespondWithError 的兜底路径；错误链中已有 *Error 时优先使用 *Error。
func (r *Registry) contextErrorNoStack(cause error) (*Error, bool) {
	var code BizCode
	switch {
	case errors.Is(cause, context.Canceled):
		code = CodeCanceled
	case errors.Is(cause, context.DeadlineExceeded):
		code = CodeDeadlineExceeded
	default:
		return nil, false
	}
	rErr := r.newErrorNoStack(code, "")
	rErr.data.cause = cause
	return rErr, true
}

// responseMessage 计算写回客户端的公开文案。
// 是否隐藏内部 Msg 由错误码类别与映射状态共同决定（见 sensitive），
// 不能只看最终 status：把 2xxxx/3xxxx 自定义映射为 4xx 也不能泄漏内部文案。
func responseMessage(e *Error) string {
	d := e.core()
	if d.publicMsg != "" {
		return d.publicMsg
	}
	if e.sensitive() {
		return publicServerErrorMessage
	}
	if d.msg == "" {
		if msg := builtinMessage(d.code); msg != "" {
			return msg
		}
		// UnmarshalJSON 只恢复错误码；未知自定义码没有内置文案时，
		// 仍需按分类给出安全兜底，避免客户端收到空 msg。
		return fallbackMessage(d.code, e.HTTPStatus())
	}
	return d.msg
}

// responseData 计算响应体的 data 字段：仅非敏感错误返回 Details，其余一律为 null。
// Details 返回深拷贝，避免响应层或后续中间件修改错误内部状态。
func responseData(e *Error) any {
	d := e.core()
	if e.sensitive() || len(d.details) == 0 {
		return nil
	}
	return cloneDetails(d.details)
}

// Recover 从 panic 中恢复，将 panic 转换为 CodePanic 错误并通过 RespondWithError 写回客户端。
// 典型用法：defer reg.Recover(c)。
//
// panic 值与完整堆栈会写入错误 metadata（不会泄漏到响应体），并通过日志始终
// 记录一次（不受 SetAutoLog 影响），便于日志排查；该错误本身不记录 errorx 调用栈，
// 因为 recover 位置只能抓到包内帧，真正的 panic 现场保存在 metadata["stack"]
// 的 debug.Stack() 文本中。
//
// 若需要过滤/重抛特定 panic（例如 net/http 的 http.ErrAbortHandler），
// 请使用 RecoverWithFilter。
func (r *Registry) Recover(c ResponseContext) {
	if p := recover(); p != nil {
		r.handleRecoveredPanic(c, p)
	}
}

// RecoverWithFilter 与 Recover 类似，但允许调用方决定是否处理某个 panic。
// filter 返回 true 表示按 CodePanic 处理；返回 false 表示保持原 panic 继续向上传播。
// filter 为 nil 时等价于 Recover。
//
// 典型用法：不吞掉 net/http 用于中止响应的 http.ErrAbortHandler：
//
//	defer reg.RecoverWithFilter(c, func(v any) bool {
//		return v != http.ErrAbortHandler
//	})
func (r *Registry) RecoverWithFilter(c ResponseContext, filter func(panicValue any) bool) {
	if p := recover(); p != nil {
		if filter != nil && !filter(p) {
			panic(p)
		}
		r.handleRecoveredPanic(c, p)
	}
}

// handleRecoveredPanic 处理已经 recover 到的 panic 值。
// 注意：recover() 必须在直接 deferred 的函数中调用，因此 Recover/RecoverWithFilter
// 各自调用 recover，本函数只负责后续转换与响应。
//
// panic 值与完整堆栈始终通过当前 logger 记录（不受 SetAutoLog 控制），
// 因为 panic 属于服务端故障现场，即使关闭了错误响应的自动日志也不能丢失。
func (r *Registry) handleRecoveredPanic(c ResponseContext, p any) {
	stack := string(debug.Stack())
	if c == nil {
		// c 为 nil 时无法写回响应，但仍需把 panic 记录到日志，避免被静默吞掉。
		r.logError("errorx: recovered panic but response context is nil",
			slog.Any("panic", p),
			slog.String("stack", stack),
		)
		return
	}
	r.logError("errorx: recovered panic",
		slog.Int("code", CodePanic.Int()),
		slog.String("message", r.Message(CodePanic)),
		slog.Any("panic", p),
		slog.String("stack", stack),
	)
	err := r.newErrorNoStack(CodePanic, "")
	err.data.metadata = map[string]any{
		"panic": p,
		"stack": stack,
	}
	// panic 现场已经在上方记录，这里不再重复写 5xx 错误日志。
	r.respondWithError(c, err, false)
}
