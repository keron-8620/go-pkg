package errorx

import (
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Options 配置一个 Registry。零值可用：使用内置错误码文案/HTTP 映射、
// slog.Default() 日志与默认开启的 5xx 自动日志。
//
// 创建 Registry 后，所有可变配置都通过 Registry 方法修改，包级不再保存
// 全局注册表或全局 autoLog/logger；不同业务、不同测试可以各自持有独立实例。
type Options struct {
	// HTTPStatuses 覆盖指定错误码的默认 HTTP 状态映射。
	HTTPStatuses map[BizCode]int

	// Messages 覆盖指定错误码的内置文案；空字符串条目会被忽略（保留内置文案）。
	Messages map[BizCode]string

	// Logger 为包内日志使用的 logger；nil 表示动态使用 slog.Default()。
	Logger *slog.Logger

	// DisableAutoLog 关闭 RespondWithError 对 5xx 的自动错误日志。
	// 默认 false，即开启；panic 日志不受此开关影响。
	DisableAutoLog bool

	// DisableStackCapture 关闭构造错误时的自动抓栈：New/Errorf/Wrap/Wrapf/
	// 以及 (*Error).WithCause 不再为服务端、依赖或映射为 5xx 的错误码捕获
	// 调用栈。显式的 NewWithStack/ErrorfWithStack 与 (*Error).WithStack 不受影响。
	// 默认 false（开启）；对吞吐敏感且已有链路追踪的调用方可关闭以省掉抓栈开销。
	DisableStackCapture bool
}

// Registry 是 errorx 的可注入运行时配置：错误码文案、HTTP 状态映射、
// logger 与自动日志开关都归属于某个 Registry 实例，互不共享。
//
// Registry 的导出方法并发安全；错误实例在创建时会把 HTTP 状态固化到自身，
// 因此创建后再修改 Registry 不会改变已存在错误的响应状态。
//
// 零值 Registry 也可直接使用：读取内置文案/状态映射与 slog.Default()，
// 注册方法会懒初始化内部 map；自动日志默认开启，与 NewRegistry(Options{})
// 的默认行为一致，可通过 SetAutoLog(false) 关闭。
//
// 配置修改（Register*/Unregister*/Reset*/Set*）建议在启动阶段完成。运行期
// 并发修改与错误创建在锁粒度上是安全的（无 data race），但一次错误创建可能
// 先后读到不同配置版本（例如先取 Msg 再取 HTTPStatus），且已创建错误的
// HTTPStatus 已在创建时固化，不会跟随后续修改。
//
// Registry 含有 sync.RWMutex 与 atomic 字段，必须在首次使用后保持唯一指针：
// 不要把 Registry 按值复制、拷贝或作为 map 的 value 直接传出，复制品会与原实例
// 各自加锁、各自维护配置，导致并发与状态不一致问题（go vet 的 copylocks 也会报告）。
type Registry struct {
	// _ 占位 noCopy 让 go vet 的 copylocks 在 Registry 被按值复制时报警。
	_ noCopy

	mu       sync.RWMutex
	statuses map[BizCode]int
	messages map[BizCode]string

	logger         atomic.Pointer[slog.Logger]
	disableAutoLog atomic.Bool
	disableStack   atomic.Bool
}

// noCopy 是 go vet copylocks 的编译期标记：含 Lock/Unlock 方法的类型一旦被按值
// 复制，vet 会报告 "assignment copies lock value"。
type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}

// 编译期确认 noCopy 满足 sync.Locker，避免静态分析把这两个方法判为未使用。
var _ sync.Locker = (*noCopy)(nil)

// NewRegistry 基于 opts 创建独立 Registry。
// opts 中的 map 会被复制，调用方后续修改不会影响 Registry。
func NewRegistry(opts Options) *Registry {
	r := &Registry{
		statuses: make(map[BizCode]int, len(opts.HTTPStatuses)),
		messages: make(map[BizCode]string, len(opts.Messages)),
	}
	r.logger.Store(opts.Logger)
	r.disableAutoLog.Store(opts.DisableAutoLog)
	r.disableStack.Store(opts.DisableStackCapture)

	for code, status := range opts.HTTPStatuses {
		if validHTTPStatus(status) {
			r.statuses[code] = status
		} else {
			r.logWarn("errorx: invalid HTTP status ignored", "code", code, "status", status)
		}
	}
	for code, msg := range opts.Messages {
		if msg != "" {
			r.messages[code] = msg
		}
	}
	return r
}

// SetLogger 注入包内日志使用的 *slog.Logger；传入 nil 恢复使用 slog.Default()。
func (r *Registry) SetLogger(logger *slog.Logger) {
	r.logger.Store(logger)
}

// Logger 返回当前生效的 logger：显式注入的实例，或 slog.Default()。
func (r *Registry) Logger() *slog.Logger {
	if logger := r.logger.Load(); logger != nil {
		return logger
	}
	return slog.Default()
}

// SetAutoLog 控制 RespondWithError 是否自动记录 5xx 错误日志。
func (r *Registry) SetAutoLog(enabled bool) {
	r.disableAutoLog.Store(!enabled)
}

// AutoLog 返回当前是否自动记录 5xx 错误日志。
func (r *Registry) AutoLog() bool {
	return !r.disableAutoLog.Load()
}

// logWarn 使用当前 logger 记录 Warn 级别日志。
func (r *Registry) logWarn(msg string, args ...any) {
	r.Logger().Warn(msg, args...)
}

// logError 使用当前 logger 记录 Error 级别日志。
func (r *Registry) logError(msg string, args ...any) {
	r.Logger().Error(msg, args...)
}

// RegisterHTTPStatus 为指定错误码自定义绑定 HTTP 状态码（并发安全）。
// 非法状态码（不是 400–599 范围内的错误响应状态码）会被忽略并记录 Warn 日志；
// 2xx/3xx 以及 204/205/304 都不可用于错误响应。
func (r *Registry) RegisterHTTPStatus(code BizCode, status int) {
	if !validHTTPStatus(status) {
		r.logWarn("errorx: invalid HTTP status ignored", "code", code, "status", status)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.statuses == nil {
		r.statuses = make(map[BizCode]int)
	}
	r.statuses[code] = status
}

// RegisterHTTPStatuses 批量自定义绑定 HTTP 状态码（并发安全）。
// 非法状态码会被跳过并记录 Warn 日志，其余条目正常生效。
func (r *Registry) RegisterHTTPStatuses(statuses map[BizCode]int) {
	r.mu.Lock()
	if r.statuses == nil {
		r.statuses = make(map[BizCode]int)
	}
	for code, status := range statuses {
		if validHTTPStatus(status) {
			r.statuses[code] = status
		}
	}
	r.mu.Unlock()

	for code, status := range statuses {
		if !validHTTPStatus(status) {
			r.logWarn("errorx: invalid HTTP status ignored", "code", code, "status", status)
		}
	}
}

// UnregisterHTTPStatus 移除指定错误码的自定义状态映射，恢复内置映射。
func (r *Registry) UnregisterHTTPStatus(code BizCode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.statuses, code)
}

// ResetHTTPStatuses 清空全部自定义状态映射，恢复内置映射。
func (r *Registry) ResetHTTPStatuses() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.statuses)
}

// HTTPStatus 返回错误码在当前 Registry 下的 HTTP 状态：自定义映射优先，
// 其次使用内置错误码的显式映射，最后按错误类别兜底。
func (r *Registry) HTTPStatus(code BizCode) int {
	r.mu.RLock()
	status, ok := r.statuses[code]
	r.mu.RUnlock()
	if ok {
		return status
	}
	return builtinHTTPStatus(code)
}

// RegisterErrorMessage 注册或覆盖单个错误码的文案（并发安全）。
// 传入空字符串表示注销自定义文案，恢复内置文案。
func (r *Registry) RegisterErrorMessage(code BizCode, msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg == "" {
		delete(r.messages, code)
		return
	}
	if r.messages == nil {
		r.messages = make(map[BizCode]string)
	}
	r.messages[code] = msg
}

// RegisterErrorMessages 批量注册或覆盖错误码文案（并发安全）。
// map 中值为空字符串的条目等同于注销自定义文案。
func (r *Registry) RegisterErrorMessages(msgs map[BizCode]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.messages == nil {
		r.messages = make(map[BizCode]string)
	}
	for code, msg := range msgs {
		if msg == "" {
			delete(r.messages, code)
			continue
		}
		r.messages[code] = msg
	}
}

// UnregisterErrorMessage 移除指定错误码的自定义文案，恢复内置文案。
func (r *Registry) UnregisterErrorMessage(code BizCode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.messages, code)
}

// ResetErrorMessages 清空全部自定义文案，恢复内置文案。
func (r *Registry) ResetErrorMessages() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.messages)
}

// Message 返回错误码在当前 Registry 下的文案：自定义文案优先，其次内置文案，
// 最后按错误码类别生成安全兜底文案（不会返回空字符串）。
func (r *Registry) Message(code BizCode) string {
	r.mu.RLock()
	msg, ok := r.messages[code]
	r.mu.RUnlock()
	if ok {
		return msg
	}
	if msg := builtinMessage(code); msg != "" {
		return msg
	}
	return fallbackMessage(code, r.HTTPStatus(code))
}

// defaultMessage 返回创建错误时使用的文案：调用方显式文案优先，其次
// Registry 自定义/内置文案，最后按错误码类别生成安全兜底文案。
func (r *Registry) defaultMessage(code BizCode, message string) string {
	if message != "" {
		return message
	}
	// Message 总会返回自定义、内置或类别兜底文案，不会为空。
	return r.Message(code)
}

// shouldCaptureStack 判断错误码在构造时是否需要自动捕获调用栈。
// 服务端错误、外部依赖错误，以及映射为 5xx 的未知错误码需要栈；
// 其余客户端/业务错误保持零额外开销。
// Options.DisableStackCapture 打开时统一关闭自动抓栈。
func (r *Registry) shouldCaptureStack(code BizCode) bool {
	if r.disableStack.Load() {
		return false
	}
	if code.IsServerError() || code.IsDependencyError() {
		return true
	}
	return r.HTTPStatus(code) >= httpStatusInternalServerError
}

// newErrorNoStack 构建 *Error 并解析默认文案/状态，不捕获调用栈。
func (r *Registry) newErrorNoStack(code BizCode, message string) *Error {
	return &Error{data: &errorData{
		code:        code,
		msg:         r.defaultMessage(code, message),
		status:      r.HTTPStatus(code),
		noAutoStack: r.disableStack.Load(),
	}}
}

// newError 构建 *Error，并按 Registry 的映射决定是否捕获调用栈。
// skip 表示 newError 之上需要额外跳过的帧数。
//
//go:noinline
func (r *Registry) newError(code BizCode, message string, skip int) *Error {
	err := r.newErrorNoStack(code, message)
	if r.shouldCaptureStack(code) {
		err.data.stack = captureStack(skip + 1)
	}
	return err
}

// New 使用指定错误码与文案构建 *Error；message 为空时使用 Registry 文案。
func (r *Registry) New(code BizCode, message string) *Error {
	return r.newError(code, message, 1)
}

// Errorf 使用指定错误码与格式化文案构建 *Error。
func (r *Registry) Errorf(code BizCode, format string, args ...any) *Error {
	return r.newError(code, fmt.Sprintf(format, args...), 1)
}

// NewWithStack 显式构建包含调用栈的 *Error（不论错误码类型，也不受
// Options.DisableStackCapture 影响）。
func (r *Registry) NewWithStack(code BizCode, message string) *Error {
	err := r.newErrorNoStack(code, message)
	err.data.stack = captureStack(1)
	return err
}

// ErrorfWithStack 基于格式化字符串显式构建包含调用栈的 *Error。
func (r *Registry) ErrorfWithStack(code BizCode, format string, args ...any) *Error {
	err := r.newErrorNoStack(code, fmt.Sprintf(format, args...))
	err.data.stack = captureStack(1)
	return err
}

// wrap 将 cause 包裹为 *Error；栈顶帧指向 wrap 的调用方。
//
//go:noinline
func (r *Registry) wrap(cause error, code BizCode, message string) *Error {
	if cause == nil || isNilInterface(cause) {
		return nil
	}
	err := r.newError(code, message, 2)
	err.data.cause = cause
	return err
}

// Wrap 将底层错误 cause 包裹为带有业务错误码的 *Error。
// 对于服务端错误、外部依赖错误与映射为 5xx 的未知错误码会记录调用栈。
// cause 为 nil 或 typed-nil（接口非 nil、底层指针为 nil）时返回 nil（不创建错误），
// 需要“无错误”语义时请由调用方自行判断。
func (r *Registry) Wrap(cause error, code BizCode, message string) *Error {
	return r.wrap(cause, code, message)
}

// Wrapf 是 Wrap 的格式化文案版本。
func (r *Registry) Wrapf(cause error, code BizCode, format string, args ...any) *Error {
	return r.wrap(cause, code, fmt.Sprintf(format, args...))
}

// WrapAt 与 Wrap 语义相同，但 skip 指定抓栈时需要额外跳过的调用帧数：
// skip 为 0 时栈顶是 WrapAt 的调用方，skip 为 1 时跳过其上一帧。
// 该参数供 db 等上层封装在包裹底层错误时保持“栈顶为业务调用方”的语义。
func (r *Registry) WrapAt(cause error, code BizCode, message string, skip int) *Error {
	if cause == nil || isNilInterface(cause) {
		return nil
	}
	err := r.newError(code, message, 1+skip)
	err.data.cause = cause
	return err
}

// Reclassify 返回 e 的深克隆，并把错误码改为 code，按当前 Registry 重新解析
// 文案与 HTTP 状态，同时清空旧的 PublicMsg（旧公开文案已不再匹配新错误码）。
// 若克隆没有调用栈且新错误码需要栈，会补充调用栈；已有栈保持不变。
// 若原错误为敏感错误而新错误码为非敏感错误，会清空旧的 Details，避免原本被
// 响应层隐藏的内部明细因重新分类而泄漏给客户端；Metadata 属于内部诊断数据，
// 不在响应体中输出，保持不变。重分类后的错误不再带有反序列化标记（fromJSON）。
// e 为 nil 时返回 nil。需要跳过额外调用帧时使用 ReclassifyAt。
func (r *Registry) Reclassify(e *Error, code BizCode) *Error {
	return r.ReclassifyAt(e, code, 1)
}

// ReclassifyAt 与 Reclassify 相同，但 skip 指定补栈时需要额外跳过的调用帧数：
// skip 为 0 时栈顶是 ReclassifyAt 的调用方，skip 为 1 时跳过其上一帧。
func (r *Registry) ReclassifyAt(e *Error, code BizCode, skip int) *Error {
	if e == nil {
		return nil
	}
	oldSensitive := e.sensitive()
	cloned := Clone(e)
	d := cloned.mutable()
	d.code = code
	d.msg = r.defaultMessage(code, "")
	d.status = r.HTTPStatus(code)
	d.publicMsg = ""
	d.fromJSON = false
	if oldSensitive && !sensitiveCode(code, d.status) {
		d.details = nil
	}
	if len(d.stack) == 0 && r.shouldCaptureStack(code) {
		d.stack = captureStack(skip + 1)
	}
	return cloned
}
