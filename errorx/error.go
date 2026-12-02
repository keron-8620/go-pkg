package errorx

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	emperror "emperror.dev/errors"
)

// Error 是 errorx 统一的结构化业务错误类型。
// 它实现了 error、errors.Unwrap、errors.Is 以及 slog.LogValuer 接口，
// 可安全地在标准库错误链（fmt.Errorf %w、errors.Join 等）中传递。
type Error struct {
	Code     BizCode `json:"code"`
	Msg      string  `json:"msg"`
	Details  []any   `json:"data,omitempty"` // 与 HTTP 响应体中的 data 字段保持一致
	metadata map[string]any
	cause    error
	stack    error
}

func newError(code BizCode, message string) *Error {
	if message == "" {
		message = defaultMsg(code)
	}
	err := &Error{
		Code: code,
		Msg:  message,
	}
	// 服务端内部错误 (2xxxx) 与外部依赖错误 (3xxxx) 默认自动捕获调用栈，
	// 便于故障排查；客户端错误 (1xxxx) 与业务错误 (4xxxx) 属于可预期结果，
	// 不记录堆栈以保持高频路径上的性能。
	if code.shouldCaptureStack() {
		err.stack = emperror.WithStackDepth(errors.New(err.Msg), 2)
	}
	return err
}

// New 使用指定错误码与文案构建 *Error；当 message 为空时使用该错误码的默认文案。
func New(code BizCode, message string) *Error {
	return newError(code, message)
}

// Errorf 使用指定错误码与格式化文案构建 *Error。
func Errorf(code BizCode, format string, args ...any) *Error {
	return newError(code, fmt.Sprintf(format, args...))
}

// NewWithStack 显式构建包含调用栈的 *Error 实例（不论错误码类型）。
func NewWithStack(code BizCode, message string) *Error {
	err := newError(code, message)
	if err.stack == nil {
		err.stack = emperror.WithStackDepth(errors.New(err.Msg), 1)
	}
	return err
}

// ErrorfWithStack 基于格式化字符串显式构建包含调用栈的 *Error 实例。
func ErrorfWithStack(code BizCode, format string, args ...any) *Error {
	err := newError(code, fmt.Sprintf(format, args...))
	if err.stack == nil {
		err.stack = emperror.WithStackDepth(errors.New(err.Msg), 1)
	}
	return err
}

// Wrap 将底层错误 cause 包裹为带有业务错误码的 *Error。
// 对于服务端错误 (2xxxx) 与外部依赖错误 (3xxxx)，会为 cause 补充调用栈
// （若 cause 尚未包含堆栈），且栈顶帧指向 Wrap 的调用方。
func Wrap(cause error, code BizCode, message string) *Error {
	if cause == nil {
		return nil
	}
	err := newError(code, message)
	if code.shouldCaptureStack() {
		err.cause = emperror.WithStackDepthIf(cause, 1)
	} else {
		err.cause = cause
	}
	return err
}

// Wrapf 是 Wrap 的格式化文案版本。
func Wrapf(cause error, code BizCode, format string, args ...any) *Error {
	return Wrap(cause, code, fmt.Sprintf(format, args...))
}

// Clone 返回 *Error 的浅克隆副本（metadata 与 Details 会被复制，避免共享修改）。
func Clone(err *Error) *Error {
	if err == nil {
		return nil
	}
	var meta map[string]any
	if len(err.metadata) > 0 {
		meta = make(map[string]any, len(err.metadata))
		maps.Copy(meta, err.metadata)
	}
	return &Error{
		Code:     err.Code,
		Msg:      err.Msg,
		Details:  append([]any(nil), err.Details...),
		metadata: meta,
		cause:    err.cause,
		stack:    err.stack,
	}
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.cause != nil {
		return fmt.Sprintf("error: code = %d msg = %s, cause = %v", e.Code, e.Msg, e.cause)
	}
	return fmt.Sprintf("error: code = %d msg = %s", e.Code, e.Msg)
}

// Unwrap 返回底层 cause，用于标准库 errors.Is/errors.As 的错误链遍历。
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Is 实现标准库错误链匹配语义：只有当 target 为 *Error 且错误码一致时返回 true。
func (e *Error) Is(target error) bool {
	if e == nil {
		return target == nil
	}
	if target == nil {
		return false
	}
	if te, ok := target.(*Error); ok {
		return te.Code == e.Code
	}
	return false
}

// WithField 返回附加单个元数据字段的克隆副本。
func (e *Error) WithField(key string, value any) *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	if err.metadata == nil {
		err.metadata = make(map[string]any, 1)
	}
	err.metadata[key] = value
	return err
}

// WithMetadata 返回附加一组元数据字段的克隆副本。
func (e *Error) WithMetadata(fields map[string]any) *Error {
	if e == nil {
		return nil
	}
	if len(fields) == 0 {
		return Clone(e)
	}
	err := Clone(e)
	if err.metadata == nil {
		err.metadata = make(map[string]any, len(fields))
	}
	maps.Copy(err.metadata, fields)
	return err
}

// WithDetails 返回附加明细数据的克隆副本，明细会通过 HTTP 响应体的 data 字段返回。
func (e *Error) WithDetails(details ...any) *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	err.Details = append(err.Details, details...)
	return err
}

// WithCause 为错误补充底层 cause（返回克隆副本）。
// 对于服务端错误 (2xxxx) 与外部依赖错误 (3xxxx)，会为 cause 补充调用栈
// （若 cause 尚未包含堆栈），且栈顶帧指向 WithCause 的调用方。
func (e *Error) WithCause(cause error) *Error {
	if e == nil || cause == nil {
		return e
	}
	err := Clone(e)
	if err.Code.shouldCaptureStack() {
		err.cause = emperror.WithStackDepthIf(cause, 1)
	} else {
		err.cause = cause
	}
	return err
}

// WithStack 为当前错误挂载或确保包含调用栈（返回克隆的新实例）。
// 若存在 cause 则确保底层 cause 包含堆栈；若无 cause 则记录当前位置调用栈。
func (e *Error) WithStack() *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	if err.cause != nil {
		err.cause = emperror.WithStackDepthIf(err.cause, 1)
	} else if err.stack == nil {
		err.stack = emperror.WithStackDepth(errors.New(err.Msg), 1)
	}
	return err
}

// Stack 返回当前错误捕获的调用栈帧文本（若无则返回空字符串）。
// 返回值仅包含栈帧本身（函数名与文件:行号），不包含错误消息；错误消息请使用 Error()。
func (e *Error) Stack() string {
	if e == nil {
		return ""
	}
	if e.cause != nil {
		return stackText(e.cause)
	}
	return stackText(e.stack)
}

// stackText 提取 err 错误链中携带的调用栈，并按帧格式化为可读文本。
// 未携带调用栈（或 err 为 nil）时返回空字符串。
func stackText(err error) string {
	if err == nil {
		return ""
	}
	var sp interface{ StackTrace() emperror.StackTrace }
	if !errors.As(err, &sp) {
		return ""
	}
	frames := sp.StackTrace()
	if len(frames) == 0 {
		return ""
	}
	var b strings.Builder
	for i, frame := range frames {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%+v", frame)
	}
	return b.String()
}

// Metadata 返回元数据字段的拷贝，避免调用方修改内部状态。
func (e *Error) Metadata() map[string]any {
	if e == nil || len(e.metadata) == 0 {
		return nil
	}
	meta := make(map[string]any, len(e.metadata))
	maps.Copy(meta, e.metadata)
	return meta
}

// Format 实现 fmt.Formatter，支持 %s、%q、%v 与 %+v（含详细信息与调用栈）。
func (e *Error) Format(s fmt.State, verb rune) {
	switch verb {
	case 'v':
		if s.Flag('+') {
			_, _ = fmt.Fprintf(s, "error: code = %d msg = %s\n", e.Code, e.Msg)
			if len(e.Details) > 0 {
				_, _ = fmt.Fprintf(s, "details: %v\n", e.Details)
			}
			if len(e.metadata) > 0 {
				_, _ = fmt.Fprintf(s, "metadata: %v\n", e.metadata)
			}
			if e.cause != nil {
				_, _ = fmt.Fprintf(s, "%+v", e.cause)
			} else if e.stack != nil {
				_, _ = fmt.Fprintf(s, "%+v", e.stack)
			}
			return
		}
		fallthrough
	case 's':
		_, _ = fmt.Fprintf(s, "%s", e.Error())
	case 'q':
		_, _ = fmt.Fprintf(s, "%q", e.Error())
	default:
		_, _ = fmt.Fprintf(s, "%%!%c(errorx.Error=%s)", verb, e.Error())
	}

}

// LogValue 实现 slog.LogValuer，输出结构化的 code/msg/data/metadata/cause/stack 属性。
// cause 与 stack 内容互不重复：cause 仅含错误消息，stack 仅含调用栈帧。
func (e *Error) LogValue() slog.Value {
	if e == nil {
		return slog.Value{}
	}
	attrs := []slog.Attr{
		slog.Int("code", int(e.Code)),
		slog.String("msg", e.Msg),
	}
	if len(e.Details) > 0 {
		attrs = append(attrs, slog.Any("data", e.Details))
	}
	if len(e.metadata) > 0 {
		attrs = append(attrs, slog.Any("metadata", e.metadata))
	}
	if e.cause != nil {
		attrs = append(attrs, slog.String("cause", e.cause.Error()))
	}
	if stack := e.Stack(); stack != "" {
		attrs = append(attrs, slog.String("stack", stack))
	}
	return slog.GroupValue(attrs...)
}

// FromError 从 err 错误链中提取最外层的 *Error。
// err 为 nil 或错误链中不存在 *Error 时返回 (nil, false)；
// 类型化 nil 指针（typed-nil）不会被误判为有效错误。
func FromError(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	if e, ok := err.(*Error); ok {
		return e, e != nil
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e, e != nil
	}
	return nil, false
}

// IsCode 判断 err 的错误链中是否包含指定业务错误码。
// 采用标准库 errors.Is 语义，可穿透 fmt.Errorf("%w")、errors.Join 与嵌套 *
// Error 包装。
func IsCode(err error, code BizCode) bool {
	return errors.Is(err, &Error{Code: code})
}

// Codes 返回错误链中出现的所有业务错误码（按出现顺序去重）。
// 与 FromError 只返回最外层 *Error 不同，Codes 可完整枚举 errors.Join
// 或嵌套包装中的全部业务错误码。
func Codes(err error) []BizCode {
	var codes []BizCode
	var walk func(error)
	walk = func(err error) {
		if err == nil {
			return
		}
		if e, ok := err.(*Error); ok {
			if e == nil {
				return
			}
			if !slices.Contains(codes, e.Code) {
				codes = append(codes, e.Code)
			}
			walk(e.cause)
			return
		}
		if multi, ok := err.(interface{ Unwrap() []error }); ok {
			for _, child := range multi.Unwrap() {
				walk(child)
			}
			return
		}
		if single, ok := err.(interface{ Unwrap() error }); ok {
			walk(single.Unwrap())
		}
	}
	walk(err)
	return codes
}
