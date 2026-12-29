package errorx

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
)

// errAbortHandlerText 与 net/http.ErrAbortHandler 的错误文本一致。
//
// Recover 必须把 net/http 用于主动中止请求的 panic 原样向上传播；但 errorx 若在
// 包级 import net/http，仅使用错误码/日志能力的 CLI 也会被迫链接 net/http
// （实测二进制约增大 3.9MB）。因此这里按错误文本识别该控制信号，并原样 re-panic
// 保持对象身份；文本契约由 fix_regression_test.go 中 import net/http 的测试钉住。
const errAbortHandlerText = "net/http: abort Handler"

// isErrAbortHandlerPanic 报告 p 是否为 net/http.ErrAbortHandler。
func isErrAbortHandlerPanic(p any) bool {
	if isNilInterface(p) {
		// typed-nil error：直接调用 Error() 可能解引用空指针，不能当作 abort 信号。
		return false
	}
	err, ok := p.(error)
	return ok && err.Error() == errAbortHandlerText
}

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
// 非 *Error 的普通错误按以下顺序映射：
//  1. context.Canceled 与 context.DeadlineExceeded 分别映射为 CodeCanceled（499）
//     与 CodeDeadlineExceeded（504）；
//  2. 实现了 BizCoder（BizCode() BizCode）的错误优先于实现了 ErrorCoder
//     （ErrorCode() int）的错误，按声明的码映射；声明 CodeOK 视为未声明，
//     继续尝试下一种接口；
//  3. 其余错误包装为 CodeSystemError。
//
// 这些兜底路径不会在包内部抓取调用栈（包内抓栈只会得到 http.go 的帧，对排障
// 没有价值；原始错误仍作为 cause 记录）。响应上下文为 nil 或 typed-nil 时无法
// 写回响应，会记录一条 Error 日志而不是静默丢弃错误。
//
// 响应体的 msg 遵循“公开/内部文案分离”：
//   - 优先使用 (*Error).PublicMsg()（通过 WithPublicMessage 设置）；
//   - 未设置时，敏感错误（2xxxxxx、3xxxxxx、未知码、最终映射为 5xx 的错误）使用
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
	// typed-nil（接口非 nil、底层指针为 nil）与 nil 等价：否则会被包装成
	// CodeSystemError，把空错误写成 500。
	if err == nil || isNilInterface(err) {
		return
	}
	if c == nil || isNilInterface(c) {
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
		} else if coderErr, coderOK := r.errorFromCoderNoStack(err); coderOK {
			rErr = coderErr
		} else {
			rErr = r.systemErrorNoStack(err)
		}
	}
	if rErr.core().code == CodeOK {
		// CodeOK 不是错误：如果误用它响应，按服务端错误处理，绝不能返回 200/code=0。
		r.logWarn("errorx: RespondWithError called with CodeOK; falling back to CodeSystemError")
		rErr = r.systemErrorNoStack(err)
	}
	if rErr.core().fromJSON {
		// 解码错误只含 code：原响应的自定义状态与文案没有随响应体传输，这里按内置
		// 映射重算，状态可能从 422 等漂移为 400。写回前给出明确提示，避免静默改变语义。
		r.logWarn("errorx: RespondWithError called with an error decoded from JSON; HTTP status falls back to the built-in mapping",
			slog.Int("code", rErr.core().code.Int()),
		)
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
// 不能只看最终 status：把 2xxxxxx/3xxxxxx 自定义映射为 4xx 也不能泄漏内部文案。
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
// http.ErrAbortHandler 是 net/http 用于主动中止响应的控制信号，默认会
// 继续向上传播（交由 net/http Server 静默处理），不会写成 500。
// 若需要过滤/重抛其他特定 panic，请使用 RecoverWithFilter。
func (r *Registry) Recover(c ResponseContext) {
	if p := recover(); p != nil {
		// http.ErrAbortHandler 是 net/http 用于主动中止响应的控制信号，
		// 标准库会静默恢复它。若在这里吞掉并写 500，会破坏 abort 语义；
		// 交给上层（net/http Server 或中间件）处理。
		if isErrAbortHandlerPanic(p) {
			panic(p)
		}
		r.handleRecoveredPanic(c, p)
	}
}

// RecoverWithFilter 与 Recover 类似，但允许调用方决定是否处理某个 panic。
// filter 返回 true 表示按 CodePanic 处理；返回 false 表示保持原 panic 继续向上传播。
// filter 为 nil 时等价于 Recover。
//
// net/http 的 ErrAbortHandler 是“中止响应”的控制信号，无论 filter 如何都原样
// 向上传播（与 Recover 一致）：吞掉它会把已中止的连接再写成 500，破坏 abort 语义。
// 因此 filter 只作用于其它 panic。
//
// 典型用法：只把业务自定义的 sentinel panic 交给自己处理：
//
//	defer reg.RecoverWithFilter(c, func(v any) bool {
//		return v != errClientGone
//	})
func (r *Registry) RecoverWithFilter(c ResponseContext, filter func(panicValue any) bool) {
	if p := recover(); p != nil {
		// http.ErrAbortHandler 必须无条件上抛：它表示连接已被中止，写回 500 会
		// 产生多余的响应并破坏 net/http 的 abort 语义。
		if isErrAbortHandlerPanic(p) {
			panic(p)
		}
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
	if c == nil || isNilInterface(c) {
		// c 为 nil/typed-nil 时无法写回响应，但仍需把 panic 记录到日志，避免被静默吞掉。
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
