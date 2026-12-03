package errorx

import (
	"fmt"
	"strconv"
	"sync"
)

// BizCode 代表业务错误码。
// 建议采用 5 位数字编码规范：
//   - 0: 成功 (OK)
//   - 1xxxx: 客户端错误 / 通用参数 / 认证授权 (对应 HTTP 4xx)
//   - 2xxxx: 服务端系统内部错误 (对应 HTTP 500)
//   - 3xxxx: 外部依赖 / 下游基础设施异常 (对应 HTTP 502 / 503 / 504)
//   - 4xxxx: 业务逻辑受阻 / 业务规则不符 (对应 HTTP 400 / 404 / 409 / 412 / 422)
type BizCode int

const (
	CodeOK BizCode = 0

	// ---------------- 1xxxx 客户端错误 / 通用参数 / 安全认证 / 认证授权 (4xx) ----------------
	// 通用参数校验
	CodeInvalidParam         BizCode = 10001 // 参数校验失败
	CodeMissingParam         BizCode = 10002 // 缺少必要参数
	CodeInvalidFormat        BizCode = 10003 // 参数格式不正确
	CodeRequestBodyTooLarge  BizCode = 10004 // 请求内容过大
	CodeUnsupportedMediaType BizCode = 10005 // 不支持的媒体类型
	CodeValidationFailed     BizCode = 10006 // 参数验证错误

	// 上下文相关
	CodeNoContext        BizCode = 10101 // 上下文为空
	CodeCanceled         BizCode = 10102 // 操作取消
	CodeDeadlineExceeded BizCode = 10103 // 操作超时

	// 安全与防重放
	CodeHostHeaderInvalid      BizCode = 10201 // Host头无效
	CodeNonceNotFound          BizCode = 10202 // 请求头缺少随机数
	CodeReplayAttack           BizCode = 10203 // 检测为重放攻击
	CodeTimestampNotFound      BizCode = 10204 // 请求头缺少时间戳
	CodeTimestampInvalid       BizCode = 10205 // 无效的时间戳
	CodeTimestampExpired       BizCode = 10206 // 时间戳已过期
	CodePasswordStrengthFailed BizCode = 10207 // 密码强度不足

	// 身份与权限认证
	CodeUnauthorized          BizCode = 10401 // 未登录或凭证无效
	CodeTokenExpired          BizCode = 10402 // 凭证已过期
	CodeForbidden             BizCode = 10403 // 无权限访问
	CodeResourceNotFound      BizCode = 10404 // 资源不存在
	CodeMethodNotAllowed      BizCode = 10405 // 请求方法不允许
	CodeRequestTimeout        BizCode = 10408 // 请求超时
	CodeResourceAlreadyExists BizCode = 10409 // 资源已存在或冲突
	CodeTokenInvalid          BizCode = 10411 // 无效的登录凭证
	CodeMissingAuth           BizCode = 10412 // 缺少认证信息
	CodeTokenTypeMismatch     BizCode = 10413 // 令牌类型不匹配
	CodeAuthFailed            BizCode = 10414 // 身份认证失败
	CodeAccountLocked         BizCode = 10415 // 账号已被锁定
	CodeTooManyRequests       BizCode = 10429 // 请求过于频繁/限流

	// CodeRateLimitExceeded 是 CodeTooManyRequests 的历史别名（原本占用 10430 独立码值）。
	//
	// Deprecated: 请直接使用 CodeTooManyRequests。
	CodeRateLimitExceeded BizCode = CodeTooManyRequests

	// ---------------- 2xxxx 服务端系统内部错误 / 数据库系统级异常 (500) ----------------
	CodeSystemError BizCode = 20000 // 系统繁忙
	CodeDBError     BizCode = 20001 // 数据服务异常
	CodeTimeout     BizCode = 20002 // 请求处理超时
	CodePanic       BizCode = 20003 // 服务内部崩溃
	CodeConfigError BizCode = 20004 // 系统配置异常
	CodeUnknown     BizCode = 20005 // 未知错误

	// 数据库系统底层异常
	CodeInvalidTransaction            BizCode = 21001 // 事务处理错误
	CodeNotImplemented                BizCode = 21002 // 功能未实现
	CodeUnsupportedRelation           BizCode = 21003 // 关联关系不支持
	CodeModelAccessibleFieldsRequired BizCode = 21004 // 模型字段不可访问
	CodeUnsupportedDriver             BizCode = 21005 // 不支持的数据库驱动
	CodeRegistered                    BizCode = 21006 // 模型已注册
	CodeDryRunModeUnsupported         BizCode = 21007 // 不支持干运行模式
	CodeInvalidDB                     BizCode = 21008 // 无效的数据库连接

	// 数据库/ORM 使用方式错误（属于服务端编程错误，按 500 处理并记录堆栈；
	// 不应作为 4xxxx 业务错误返回 400，否则会把内部 bug 伪装成客户端参数问题）。
	CodeMissingWhereClause   BizCode = 21009 // 缺少where条件
	CodePrimaryKeyRequired   BizCode = 21010 // 主键未设置
	CodeModelValueRequired   BizCode = 21011 // 模型值未设置
	CodeSubQueryRequired     BizCode = 21012 // 子查询未设置
	CodeInvalidData          BizCode = 21013 // 无效的数据
	CodeInvalidField         BizCode = 21014 // 无效的字段
	CodeEmptySlice           BizCode = 21015 // 数组不能为空
	CodeInvalidValue         BizCode = 21016 // 无效的数据类型
	CodeInvalidValueOfLength BizCode = 21017 // 关联值无效, 长度不匹配
	CodePreloadNotAllowed    BizCode = 21018 // 使用计数时不允许预加载

	// ---------------- 3xxxx 外部依赖 / 下游基础设施 / 远程通信连接 (502 / 503 / 504) ----------------
	CodeExternalError   BizCode = 30000 // 依赖服务异常
	CodeThirdPartyError BizCode = 30001 // 第三方服务异常
	CodeCacheError      BizCode = 30002 // 缓存服务异常
	CodeMQError         BizCode = 30003 // 消息队列异常
	CodeRPCError        BizCode = 30004 // 下游RPC异常
	CodeGatewayTimeout  BizCode = 30005 // 网关上游超时

	// 远程连接服务 (SSH / WinRM)
	CodeSSHConnectionFailed   BizCode = 31001 // SSH连接失败
	CodeSSHKeyDeployFailed    BizCode = 31002 // SSH密钥部署失败
	CodeWinRMConnectionFailed BizCode = 31003 // WinRM连接失败
	CodeProtocolUnsupported   BizCode = 31004 // 不支持的连接协议

	// ---------------- 4xxxx 业务逻辑受阻 / 业务规则不符 (400 / 404 / 409 / 412 / 422) ----------------
	CodeBusinessError          BizCode = 40000 // 业务处理失败
	CodePreconditionFailed     BizCode = 40001 // 业务前置条件不满足
	CodeOperationNotAllowed    BizCode = 40002 // 当前状态不允许此操作
	CodeOptimisticLockFailed   BizCode = 40003 // 数据已被修改/版本冲突
	CodeDataIntegrityViolation BizCode = 40004 // 数据完整性约束冲突

	// 数据库业务与数据约束
	CodeDuplicatedKey           BizCode = 41002 // 唯一性约束冲突
	CodeForeignKeyViolated      BizCode = 41003 // 外键约束冲突
	CodeCheckConstraintViolated BizCode = 41004 // 检查约束冲突

	// CodeRecordNotFound 是 CodeResourceNotFound 的历史别名（原本占用 41001 独立码值，
	// 容易与 1xxxx 客户端错误混淆），映射到统一的 10404 资源不存在语义。
	//
	// Deprecated: 请直接使用 CodeResourceNotFound。
	CodeRecordNotFound BizCode = CodeResourceNotFound
)

// 以下 HTTP 状态码常量与标准库 net/http 的取值一致。
// 这里使用本地数值常量而不是 import net/http：仅需错误码/日志能力的调用方
// （例如 CLI 工具）不必把整个 net/http 包编译进二进制（实测可减少约 3.5MB）。
// 映射结果由测试与 net/http 的标准常量逐一对照，保证取值不会漂移。
const (
	httpStatusOK                    = 200
	httpStatusBadRequest            = 400
	httpStatusUnauthorized          = 401
	httpStatusForbidden             = 403
	httpStatusNotFound              = 404
	httpStatusMethodNotAllowed      = 405
	httpStatusRequestTimeout        = 408
	httpStatusConflict              = 409
	httpStatusPreconditionFailed    = 412
	httpStatusRequestEntityTooLarge = 413
	httpStatusUnsupportedMediaType  = 415
	httpStatusTooManyRequests       = 429
	httpStatusInternalServerError   = 500
	httpStatusNotImplemented        = 501
	httpStatusBadGateway            = 502
	httpStatusServiceUnavailable    = 503
	httpStatusGatewayTimeout        = 504
	httpStatusClientClosedRequest   = 499 // nginx 扩展的 "Client Closed Request"
)

var (
	httpStatusMu       sync.RWMutex
	customHTTPStatuses = make(map[BizCode]int)
)

// validHTTPStatus 判断状态码是否适合作为带 JSON body 的最终 HTTP 响应。
// 除 200–599 范围外，还排除 204/205/304：这些状态码按 RFC 不允许/通常不携带
// 响应体，用 AbortWithStatusJSON 写回时多数框架会丢弃 body 或直接 panic。
func validHTTPStatus(status int) bool {
	if status < 200 || status > 599 {
		return false
	}
	switch status {
	case 204, 205, 304:
		return false
	default:
		return true
	}
}

// RegisterHTTPStatus 为指定错误码自定义绑定的 HTTP 状态码（并发安全）。
// 非法状态码（不在 200–599 范围内，或为 204/205/304）会被忽略并记录一条 Warn 日志。
func RegisterHTTPStatus(code BizCode, status int) {
	if !validHTTPStatus(status) {
		logWarn("errorx: invalid HTTP status ignored", "code", code, "status", status)
		return
	}
	httpStatusMu.Lock()
	defer httpStatusMu.Unlock()
	customHTTPStatuses[code] = status
}

// RegisterHTTPStatuses 批量自定义绑定的 HTTP 状态码（并发安全）。
// 非法状态码（不在 200–599 范围内，或为 204/205/304）会被跳过并记录 Warn 日志，
// 其余条目正常生效。
func RegisterHTTPStatuses(statuses map[BizCode]int) {
	httpStatusMu.Lock()
	for code, status := range statuses {
		if validHTTPStatus(status) {
			customHTTPStatuses[code] = status
		}
	}
	httpStatusMu.Unlock()

	for code, status := range statuses {
		if !validHTTPStatus(status) {
			logWarn("errorx: invalid HTTP status ignored", "code", code, "status", status)
		}
	}
}

// UnregisterHTTPStatus 移除指定错误码自定义绑定的 HTTP 状态码（并发安全），恢复默认映射。
func UnregisterHTTPStatus(code BizCode) {
	httpStatusMu.Lock()
	defer httpStatusMu.Unlock()
	delete(customHTTPStatuses, code)
}

// ResetHTTPStatuses 清空所有自定义绑定的 HTTP 状态码（并发安全），恢复全部默认映射。
func ResetHTTPStatuses() {
	httpStatusMu.Lock()
	defer httpStatusMu.Unlock()
	clear(customHTTPStatuses)
}

// Int 返回整型错误码。
func (c BizCode) Int() int {
	return int(c)
}

// String 实现 fmt.Stringer，返回错误码的数字字符串。
func (c BizCode) String() string {
	return strconv.Itoa(int(c))
}

// Message 获取当前错误码的默认文案描述。
func (c BizCode) Message() string {
	return defaultMsg(c)
}

// IsSuccess 判断是否为成功码。
func (c BizCode) IsSuccess() bool {
	return c == CodeOK
}

// IsClientError 判断是否为客户端通用错误/参数错误/认证权限错误 (1xxxx)。
func (c BizCode) IsClientError() bool {
	return c >= 10000 && c < 20000
}

// IsServerError 判断是否为服务端系统内部错误 (2xxxx)。
func (c BizCode) IsServerError() bool {
	return c >= 20000 && c < 30000
}

// IsDependencyError 判断是否为外部依赖/下游组件错误 (3xxxx)。
func (c BizCode) IsDependencyError() bool {
	return c >= 30000 && c < 40000
}

// IsBusinessError 判断是否为业务规则/逻辑冲突错误 (4xxxx)。
func (c BizCode) IsBusinessError() bool {
	return c >= 40000 && c < 50000
}

// shouldCaptureStack 判断当前错误码在构造时是否需要自动捕获调用栈。
// 服务端内部错误 (2xxxx) 与外部依赖错误 (3xxxx) 需要栈信息辅助排障；
// CodeDeadlineExceeded 虽然归在 1xxxx（通常是调用方传入的 context 超时），
// 但经常由服务端/下游耗时导致，因此同样保留调用栈用于定位。
// 其余客户端错误与业务错误属于可预期结果，不自动抓栈以保持性能。
//
// 未落入 2xxxx/3xxxx 的未知错误码（例如自定义的 59999）按 HTTP 语义兜底：
// 只要映射为 5xx（且不属于 1xxxx/4xxxx 类别），同样视为服务端错误并抓栈，
// 避免“状态码 500 却没有调用栈”的排障盲区。
func (c BizCode) shouldCaptureStack() bool {
	if c.IsServerError() || c.IsDependencyError() || c == CodeDeadlineExceeded || c == CodeNoContext {
		return true
	}
	return !c.IsClientError() && !c.IsBusinessError() && c.HTTPStatus() >= httpStatusInternalServerError
}

// Error 基于当前错误码构建 *Error 实例。
// 仅使用第一个参数 msg[0] 作为文案；未传入或 msg[0] 为空时自动使用默认文案，
// 多余参数会被忽略（保留变参是为了兼容无文案调用）。
// 当错误码为服务端错误 (2xxxx)、外部依赖错误 (3xxxx)、CodeDeadlineExceeded
// 或映射为 5xx 的未知错误码时，会自动记录调用栈。
func (c BizCode) Error(msg ...string) *Error {
	m := ""
	if len(msg) > 0 && msg[0] != "" {
		m = msg[0]
	}
	return newError(c, m, 1)
}

// Errorf 基于当前错误码与格式化字符串构建 *Error 实例。
// 当错误码为服务端错误 (2xxxx)、外部依赖错误 (3xxxx)、CodeDeadlineExceeded
// 或映射为 5xx 的未知错误码时，会自动记录调用栈。
func (c BizCode) Errorf(format string, args ...any) *Error {
	return newError(c, fmt.Sprintf(format, args...), 1)
}

// ErrorWithStack 基于当前错误码构建显式携带调用栈的 *Error 实例（不论错误码类型）。
// 若未传入 msg 或 msg[0] 为空，则自动使用默认文案；多余参数会被忽略。
// 栈顶帧指向 ErrorWithStack 的调用方。
func (c BizCode) ErrorWithStack(msg ...string) *Error {
	m := ""
	if len(msg) > 0 && msg[0] != "" {
		m = msg[0]
	}
	err := newErrorNoStack(c, m)
	err.data.stack = captureStack(1)
	return err
}

// ErrorfWithStack 基于当前错误码与格式化字符串构建显式携带调用栈的 *Error 实例。
// 栈顶帧指向 ErrorfWithStack 的调用方。
func (c BizCode) ErrorfWithStack(format string, args ...any) *Error {
	err := newErrorNoStack(c, fmt.Sprintf(format, args...))
	err.data.stack = captureStack(1)
	return err
}

// HTTPStatus 获取当前错误码推荐映射的 HTTP 状态码。
// 优先返回通过 RegisterHTTPStatus(s) 注册的自定义映射，其次按错误码语义精确匹配，
// 最后按 1xxxx/2xxxx/3xxxx/4xxxx 分类兜底。
func (c BizCode) HTTPStatus() int {
	// 优先查询自定义映射
	httpStatusMu.RLock()
	if status, ok := customHTTPStatuses[c]; ok {
		httpStatusMu.RUnlock()
		return status
	}
	httpStatusMu.RUnlock()

	// 特殊精确匹配
	switch c {
	case CodeOK:
		return httpStatusOK
	case CodeUnauthorized, CodeTokenExpired, CodeTokenInvalid, CodeMissingAuth, CodeTokenTypeMismatch, CodeAuthFailed:
		return httpStatusUnauthorized
	case CodeForbidden, CodeAccountLocked:
		return httpStatusForbidden
	case CodeResourceNotFound:
		return httpStatusNotFound
	case CodeMethodNotAllowed:
		return httpStatusMethodNotAllowed
	case CodeResourceAlreadyExists, CodeDuplicatedKey, CodeForeignKeyViolated, CodeOptimisticLockFailed,
		CodeDataIntegrityViolation, CodeCheckConstraintViolated, CodeOperationNotAllowed:
		return httpStatusConflict
	case CodePreconditionFailed:
		return httpStatusPreconditionFailed
	case CodeRequestBodyTooLarge:
		return httpStatusRequestEntityTooLarge
	case CodeUnsupportedMediaType:
		return httpStatusUnsupportedMediaType
	case CodeTooManyRequests:
		return httpStatusTooManyRequests
	case CodeRequestTimeout:
		return httpStatusRequestTimeout
	case CodeCanceled:
		// 客户端主动取消请求：既不是成功，也不应误报为服务端 5xx。
		return httpStatusClientClosedRequest
	case CodeTimeout, CodeGatewayTimeout, CodeDeadlineExceeded:
		return httpStatusGatewayTimeout
	case CodeNoContext:
		// 上下文为空属于调用方漏传 context 的服务端编程错误，不能伪装成 400
		// 让客户端误以为参数有问题；按内部错误记录堆栈并返回 500。
		return httpStatusInternalServerError
	case CodeExternalError, CodeThirdPartyError, CodeRPCError:
		return httpStatusBadGateway
	case CodeCacheError, CodeMQError:
		// 缓存/消息队列等“服务暂不可用”场景使用 503，区别于上游返回异常（502）。
		return httpStatusServiceUnavailable
	case CodeNotImplemented:
		return httpStatusNotImplemented
	}

	// 区间兜底匹配
	switch {
	case c.IsClientError():
		return httpStatusBadRequest
	case c.IsServerError():
		return httpStatusInternalServerError
	case c.IsDependencyError():
		return httpStatusBadGateway
	case c.IsBusinessError():
		return httpStatusBadRequest
	default:
		return httpStatusInternalServerError
	}
}

// defaultMsg 根据错误码获取默认提示信息。
func defaultMsg(c BizCode) string {
	if msg := GetErrorMessage(c); msg != "" {
		return msg
	}
	switch {
	case c.IsServerError():
		return "内部服务错误"
	case c.IsDependencyError():
		return "依赖服务异常，请稍后重试"
	case c.IsBusinessError():
		return "操作失败"
	}
	// 未落入 1xxxx–4xxxx 的未知码（例如 59999、999）按 HTTP 语义兜底：
	// HTTPStatus 返回 5xx 时给安全的服务端文案，避免“状态 500 但提示参数错误”的自相矛盾。
	if c.HTTPStatus() >= httpStatusInternalServerError {
		return "内部服务错误"
	}
	return "请求参数有误"
}

// HTTPStatus 根据 *Error 获取对应的 HTTP 状态码。
// 若 e 为 nil 则返回 200 (OK)。
func HTTPStatus(e *Error) int {
	if e == nil {
		return httpStatusOK
	}
	return e.core().code.HTTPStatus()
}
