package errorx

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync/atomic"
)

// ResponseContext 抽象 Web 框架的响应上下文（例如 Gin 的 *gin.Context）。
type ResponseContext interface {
	AbortWithStatusJSON(code int, jsonObj any)
}

// autoLog 控制 RespondWithError 是否自动记录服务端错误日志，默认开启。
var autoLog = func() *atomic.Bool {
	b := new(atomic.Bool)
	b.Store(true)
	return b
}()

// SetAutoLog 控制 RespondWithError 是否自动将 5xx 服务端错误通过 slog.Default()
// 记录为 Error 级别日志（默认开启）。关闭后仍会正常写回错误响应，只是不再自动打日志。
func SetAutoLog(enabled bool) {
	autoLog.Store(enabled)
}

// RespondWithError 将 err 统一转换为 {code,msg,data} 响应体并写回客户端。
// 非 *Error 的普通错误会被包装为 CodeSystemError；
// 当响应状态码为 5xx 且自动日志开启时，会通过 slog.Default() 记录一次错误日志（含 cause 与调用栈）。
func RespondWithError(c ResponseContext, err error) {
	if c == nil || err == nil {
		return
	}

	rErr, ok := FromError(err)
	if !ok {
		rErr = CodeSystemError.Error().WithCause(err)
	}

	status := rErr.Code.HTTPStatus()
	if autoLog.Load() && status >= http.StatusInternalServerError {
		slog.Error("errorx: responding with server error",
			slog.Int("status", status),
			slog.Any("error", rErr),
		)
	}

	resp := map[string]any{
		"code": rErr.Code.Int(),
		"msg":  rErr.Msg,
		"data": nil,
	}
	if len(rErr.Details) > 0 {
		resp["data"] = rErr.Details
	}

	c.AbortWithStatusJSON(status, resp)
}

// Recover 从 panic 中恢复，将 panic 转换为 CodePanic 错误并通过 RespondWithError 写回客户端。
// 典型用法：defer errorx.Recover(c)。
// panic 值与完整堆栈会写入错误 metadata（不会泄漏到响应体），便于日志排查。
func Recover(c ResponseContext) {
	if r := recover(); r != nil {
		if c == nil {
			// c 为 nil 时无法写回响应，但仍需把 panic 记录到日志，避免被静默吞掉。
			slog.Error("errorx: recovered panic but response context is nil",
				slog.Any("panic", r),
				slog.String("stack", string(debug.Stack())),
			)
			return
		}
		err := CodePanic.Error().WithMetadata(map[string]any{
			"panic": r,
			"stack": string(debug.Stack()),
		})
		RespondWithError(c, err)
	}
}
