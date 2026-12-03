package errorx

import (
	"log/slog"
	"sync/atomic"
)

// testRegistry 是所有包内测试共享的默认 Registry。
// 生产代码不再提供包级可变状态；测试通过本文件的小包装复用旧调用形式，
// 同时新增的 registry_test.go 直接覆盖注入与隔离行为。
var testRegistry = NewRegistry(Options{})

// testAutoLog 只用于兼容 http_test.go 中对旧包级 autoLog 的读取；
// 实际状态始终来自 testRegistry。
var testAutoLog atomic.Bool

// autoLog 兼容旧测试对包级 autoLog 的读取；真实状态由 SetAutoLog 同步写入 testAutoLog。
var autoLog = &testAutoLog

func New(code BizCode, message string) *Error { return testRegistry.New(code, message) }

func Errorf(code BizCode, format string, args ...any) *Error {
	return testRegistry.Errorf(code, format, args...)
}

func NewWithStack(code BizCode, message string) *Error {
	return testRegistry.NewWithStack(code, message)
}

func ErrorfWithStack(code BizCode, format string, args ...any) *Error {
	return testRegistry.ErrorfWithStack(code, format, args...)
}

func Wrap(cause error, code BizCode, message string) *Error {
	return testRegistry.Wrap(cause, code, message)
}

func Wrapf(cause error, code BizCode, format string, args ...any) *Error {
	return testRegistry.Wrapf(cause, code, format, args...)
}

func FromDBError(err error, msg ...string) *Error { return testRegistry.FromDBError(err, msg...) }

func RespondWithError(c ResponseContext, err error) { testRegistry.RespondWithError(c, err) }

func Recover(c ResponseContext) { testRegistry.Recover(c) }

func RecoverWithFilter(c ResponseContext, filter func(any) bool) {
	testRegistry.RecoverWithFilter(c, filter)
}

func SetAutoLog(enabled bool) {
	testRegistry.SetAutoLog(enabled)
	testAutoLog.Store(enabled)
}

func SetLogger(logger *slog.Logger) { testRegistry.SetLogger(logger) }

func currentLogger() *slog.Logger { return testRegistry.Logger() }

func logWarn(msg string, args ...any)  { testRegistry.logWarn(msg, args...) }
func logError(msg string, args ...any) { testRegistry.logError(msg, args...) }

func newErrorNoStack(code BizCode, message string) *Error {
	return testRegistry.newErrorNoStack(code, message)
}

func RegisterHTTPStatus(code BizCode, status int) { testRegistry.RegisterHTTPStatus(code, status) }

func RegisterHTTPStatuses(statuses map[BizCode]int) {
	testRegistry.RegisterHTTPStatuses(statuses)
}

func UnregisterHTTPStatus(code BizCode) { testRegistry.UnregisterHTTPStatus(code) }

func ResetHTTPStatuses() { testRegistry.ResetHTTPStatuses() }

func RegisterErrorMessage(code BizCode, msg string) {
	testRegistry.RegisterErrorMessage(code, msg)
}

func RegisterErrorMessages(msgs map[BizCode]string) {
	testRegistry.RegisterErrorMessages(msgs)
}

func UnregisterErrorMessage(code BizCode) { testRegistry.UnregisterErrorMessage(code) }

func ResetErrorMessages() { testRegistry.ResetErrorMessages() }

func GetErrorMessage(code BizCode) string { return testRegistry.Message(code) }

func HTTPStatus(err *Error) int {
	if err == nil {
		return httpStatusOK
	}
	return err.HTTPStatus()
}

func (c BizCode) Message() string          { return testRegistry.Message(c) }
func (c BizCode) HTTPStatus() int          { return testRegistry.HTTPStatus(c) }
func (c BizCode) shouldCaptureStack() bool { return testRegistry.shouldCaptureStack(c) }

func (c BizCode) Error(msg ...string) *Error {
	m := ""
	if len(msg) > 0 {
		m = msg[0]
	}
	return testRegistry.New(c, m)
}

func (c BizCode) Errorf(format string, args ...any) *Error {
	return testRegistry.Errorf(c, format, args...)
}

func (c BizCode) ErrorWithStack(msg ...string) *Error {
	m := ""
	if len(msg) > 0 {
		m = msg[0]
	}
	return testRegistry.NewWithStack(c, m)
}

func (c BizCode) ErrorfWithStack(format string, args ...any) *Error {
	return testRegistry.ErrorfWithStack(c, format, args...)
}
