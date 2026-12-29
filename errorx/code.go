package errorx

import "strconv"

// BizCode 代表业务错误码，采用 7 位数字编码规范 X SSS NNN：
//   - 0: 成功 (OK)
//   - X: 错误类别，1 客户端错误 / 2 服务端内部错误 / 3 外部依赖错误 / 4 业务规则错误
//   - SSS: 服务编号，000 为 errorx 内置错误码保留，001–999 可供各微服务划分；
//     分类（IsClientError 等）只由 X 决定，同一服务可在不同 X 下定义客户端/服务端等错误
//   - NNN: 服务内序号，内置错误码按语义分组占用 001–051
//
// 内置错误码的 HTTP 状态码在 builtinHTTPStatuses 中按码显式映射；未登记的错误码
// （包括各业务服务自定义的错误码）按类别使用默认状态：1/4 → 400、2 → 500、3 → 502。
// 如需不同状态（如 401、403、404、409、412、429），通过 Registry.RegisterHTTPStatus
// 为具体错误码注册即可。
type BizCode int

const (
	CodeOK BizCode = 0

	// ---------------- 1xxxxxx 客户端错误 / 通用参数 / 安全认证 / 认证授权 (4xx) ----------------
	// 通用参数校验 (400)
	CodeInvalidParam     BizCode = 1000001 // 参数校验失败
	CodeMissingParam     BizCode = 1000002 // 缺少必要参数
	CodeInvalidFormat    BizCode = 1000003 // 参数格式不正确
	CodeValidationFailed BizCode = 1000004 // 参数验证错误

	// 安全与防重放 (400)
	CodeHostHeaderInvalid      BizCode = 1000011 // Host头无效
	CodeNonceNotFound          BizCode = 1000012 // 请求头缺少随机数
	CodeReplayAttack           BizCode = 1000013 // 检测为重放攻击
	CodeTimestampNotFound      BizCode = 1000014 // 请求头缺少时间戳
	CodeTimestampInvalid       BizCode = 1000015 // 无效的时间戳
	CodeTimestampExpired       BizCode = 1000016 // 时间戳已过期
	CodePasswordStrengthFailed BizCode = 1000017 // 密码强度不足

	// 身份认证 (401)
	CodeUnauthorized      BizCode = 1000021 // 未登录或凭证无效
	CodeTokenExpired      BizCode = 1000022 // 凭证已过期
	CodeTokenInvalid      BizCode = 1000023 // 无效的登录凭证
	CodeMissingAuth       BizCode = 1000024 // 缺少认证信息
	CodeTokenTypeMismatch BizCode = 1000025 // 令牌类型不匹配
	CodeAuthFailed        BizCode = 1000026 // 身份认证失败

	// 权限与访问控制 (403)
	CodeForbidden     BizCode = 1000031 // 无权限访问
	CodeAccountLocked BizCode = 1000032 // 账号已被锁定

	// 资源与请求 (404 / 405 / 408 / 409 / 413 / 415 / 429)
	CodeResourceNotFound      BizCode = 1000041 // 资源不存在
	CodeMethodNotAllowed      BizCode = 1000042 // 请求方法不允许
	CodeRequestTimeout        BizCode = 1000043 // 请求超时
	CodeResourceAlreadyExists BizCode = 1000044 // 资源已存在或冲突
	CodeRequestBodyTooLarge   BizCode = 1000045 // 请求内容过大
	CodeUnsupportedMediaType  BizCode = 1000046 // 不支持的媒体类型
	CodeTooManyRequests       BizCode = 1000047 // 请求过于频繁/限流

	// 客户端主动取消 (499)
	CodeCanceled BizCode = 1000051 // 操作取消

	// ---------------- 2xxxxxx 服务端系统内部错误 / 数据库系统级异常 (5xx) ----------------
	// 上下文与通用内部错误 (500)
	CodeSystemError BizCode = 2000001 // 系统繁忙
	CodeDBError     BizCode = 2000002 // 数据服务异常
	CodePanic       BizCode = 2000003 // 服务内部崩溃
	CodeConfigError BizCode = 2000004 // 系统配置异常
	CodeUnknown     BizCode = 2000005 // 未知错误
	CodeNoContext   BizCode = 2000006 // 上下文为空（调用方漏传 context，属于服务端编程错误）

	// 数据库系统底层异常 (500)
	CodeInvalidTransaction            BizCode = 2000011 // 事务处理错误
	CodeUnsupportedRelation           BizCode = 2000012 // 关联关系不支持
	CodeModelAccessibleFieldsRequired BizCode = 2000013 // 模型字段不可访问
	CodeUnsupportedDriver             BizCode = 2000014 // 不支持的数据库驱动
	CodeRegistered                    BizCode = 2000015 // 模型已注册
	CodeDryRunModeUnsupported         BizCode = 2000016 // 不支持干运行模式
	CodeInvalidDB                     BizCode = 2000017 // 无效的数据库连接

	// 数据库/ORM 使用方式错误（属于服务端编程错误，按 500 处理并记录堆栈；
	// 不应作为 400xxxx 业务错误返回 400，否则会把内部 bug 伪装成客户端参数问题）。
	CodeMissingWhereClause   BizCode = 2000021 // 缺少where条件
	CodePrimaryKeyRequired   BizCode = 2000022 // 主键未设置
	CodeModelValueRequired   BizCode = 2000023 // 模型值未设置
	CodeSubQueryRequired     BizCode = 2000024 // 子查询未设置
	CodeInvalidData          BizCode = 2000025 // 无效的数据
	CodeInvalidField         BizCode = 2000026 // 无效的字段
	CodeEmptySlice           BizCode = 2000027 // 数组不能为空
	CodeInvalidValue         BizCode = 2000028 // 无效的数据类型
	CodeInvalidValueOfLength BizCode = 2000029 // 关联值无效, 长度不匹配
	CodePreloadNotAllowed    BizCode = 2000030 // 使用计数时不允许预加载

	// 功能与超时 (501 / 504)
	CodeNotImplemented   BizCode = 2000041 // 功能未实现
	CodeTimeout          BizCode = 2000042 // 请求处理超时
	CodeDeadlineExceeded BizCode = 2000043 // 操作超时

	// ---------------- 3xxxxxx 外部依赖 / 下游基础设施 / 远程通信连接 (5xx) ----------------
	// 下游服务异常 (502)
	CodeExternalError   BizCode = 3000001 // 依赖服务异常
	CodeThirdPartyError BizCode = 3000002 // 第三方服务异常
	CodeRPCError        BizCode = 3000003 // 下游RPC异常

	// 远程连接服务 (502)
	CodeSSHConnectionFailed   BizCode = 3000004 // SSH连接失败
	CodeSSHKeyDeployFailed    BizCode = 3000005 // SSH密钥部署失败
	CodeWinRMConnectionFailed BizCode = 3000006 // WinRM连接失败
	CodeProtocolUnsupported   BizCode = 3000007 // 不支持的连接协议

	// 暂不可用 (503)
	CodeCacheError BizCode = 3000011 // 缓存服务异常
	CodeMQError    BizCode = 3000012 // 消息队列异常

	// 上游超时 (504)
	CodeGatewayTimeout BizCode = 3000021 // 网关上游超时

	// ---------------- 4xxxxxx 业务逻辑受阻 / 业务规则不符 (400 / 409 / 412) ----------------
	// 通用业务错误 (400)
	CodeBusinessError BizCode = 4000001 // 业务处理失败

	// 状态与数据冲突 (409)
	CodeOperationNotAllowed     BizCode = 4000011 // 当前状态不允许此操作
	CodeOptimisticLockFailed    BizCode = 4000012 // 数据已被修改/版本冲突
	CodeDataIntegrityViolation  BizCode = 4000013 // 数据完整性约束冲突
	CodeDuplicatedKey           BizCode = 4000014 // 唯一性约束冲突
	CodeForeignKeyViolated      BizCode = 4000015 // 外键约束冲突
	CodeCheckConstraintViolated BizCode = 4000016 // 检查约束冲突

	// 前置条件 (412)
	CodePreconditionFailed BizCode = 4000021 // 业务前置条件不满足
)

// 错误码类别区间：X 决定类别，后续 6 位（SSSNNN）不参与分类。
const (
	codeClientMin     BizCode = 1_000_000
	codeServerMin     BizCode = 2_000_000
	codeDependencyMin BizCode = 3_000_000
	codeBusinessMin   BizCode = 4_000_000
	codeBusinessMax   BizCode = 4_999_999
)

// builtinHTTPStatuses 是内置错误码到 HTTP 状态的显式映射。
// 未列出的自定义错误码按类别使用默认状态（1/4 → 400、2 → 500、3 → 502）。
var builtinHTTPStatuses = map[BizCode]int{
	// 客户端错误
	CodeInvalidParam:           httpStatusBadRequest,
	CodeMissingParam:           httpStatusBadRequest,
	CodeInvalidFormat:          httpStatusBadRequest,
	CodeValidationFailed:       httpStatusBadRequest,
	CodeHostHeaderInvalid:      httpStatusBadRequest,
	CodeNonceNotFound:          httpStatusBadRequest,
	CodeReplayAttack:           httpStatusBadRequest,
	CodeTimestampNotFound:      httpStatusBadRequest,
	CodeTimestampInvalid:       httpStatusBadRequest,
	CodeTimestampExpired:       httpStatusBadRequest,
	CodePasswordStrengthFailed: httpStatusBadRequest,
	CodeUnauthorized:           httpStatusUnauthorized,
	CodeTokenExpired:           httpStatusUnauthorized,
	CodeTokenInvalid:           httpStatusUnauthorized,
	CodeMissingAuth:            httpStatusUnauthorized,
	CodeTokenTypeMismatch:      httpStatusUnauthorized,
	CodeAuthFailed:             httpStatusUnauthorized,
	CodeForbidden:              httpStatusForbidden,
	CodeAccountLocked:          httpStatusForbidden,
	CodeResourceNotFound:       httpStatusNotFound,
	CodeMethodNotAllowed:       httpStatusMethodNotAllowed,
	CodeRequestTimeout:         httpStatusRequestTimeout,
	CodeResourceAlreadyExists:  httpStatusConflict,
	CodeRequestBodyTooLarge:    httpStatusRequestEntityTooLarge,
	CodeUnsupportedMediaType:   httpStatusUnsupportedMediaType,
	CodeTooManyRequests:        httpStatusTooManyRequests,
	CodeCanceled:               httpStatusClientClosedRequest,

	// 服务端错误
	CodeSystemError:                   httpStatusInternalServerError,
	CodeDBError:                       httpStatusInternalServerError,
	CodePanic:                         httpStatusInternalServerError,
	CodeConfigError:                   httpStatusInternalServerError,
	CodeUnknown:                       httpStatusInternalServerError,
	CodeNoContext:                     httpStatusInternalServerError,
	CodeInvalidTransaction:            httpStatusInternalServerError,
	CodeUnsupportedRelation:           httpStatusInternalServerError,
	CodeModelAccessibleFieldsRequired: httpStatusInternalServerError,
	CodeUnsupportedDriver:             httpStatusInternalServerError,
	CodeRegistered:                    httpStatusInternalServerError,
	CodeDryRunModeUnsupported:         httpStatusInternalServerError,
	CodeInvalidDB:                     httpStatusInternalServerError,
	CodeMissingWhereClause:            httpStatusInternalServerError,
	CodePrimaryKeyRequired:            httpStatusInternalServerError,
	CodeModelValueRequired:            httpStatusInternalServerError,
	CodeSubQueryRequired:              httpStatusInternalServerError,
	CodeInvalidData:                   httpStatusInternalServerError,
	CodeInvalidField:                  httpStatusInternalServerError,
	CodeEmptySlice:                    httpStatusInternalServerError,
	CodeInvalidValue:                  httpStatusInternalServerError,
	CodeInvalidValueOfLength:          httpStatusInternalServerError,
	CodePreloadNotAllowed:             httpStatusInternalServerError,
	CodeNotImplemented:                httpStatusNotImplemented,
	CodeTimeout:                       httpStatusGatewayTimeout,
	CodeDeadlineExceeded:              httpStatusGatewayTimeout,

	// 外部依赖错误
	CodeExternalError:         httpStatusBadGateway,
	CodeThirdPartyError:       httpStatusBadGateway,
	CodeRPCError:              httpStatusBadGateway,
	CodeSSHConnectionFailed:   httpStatusBadGateway,
	CodeSSHKeyDeployFailed:    httpStatusBadGateway,
	CodeWinRMConnectionFailed: httpStatusBadGateway,
	CodeProtocolUnsupported:   httpStatusBadGateway,
	CodeCacheError:            httpStatusServiceUnavailable,
	CodeMQError:               httpStatusServiceUnavailable,
	CodeGatewayTimeout:        httpStatusGatewayTimeout,

	// 业务错误
	CodeBusinessError:           httpStatusBadRequest,
	CodeOperationNotAllowed:     httpStatusConflict,
	CodeOptimisticLockFailed:    httpStatusConflict,
	CodeDataIntegrityViolation:  httpStatusConflict,
	CodeDuplicatedKey:           httpStatusConflict,
	CodeForeignKeyViolated:      httpStatusConflict,
	CodeCheckConstraintViolated: httpStatusConflict,
	CodePreconditionFailed:      httpStatusPreconditionFailed,
}

// 以下 HTTP 状态码常量与标准库 net/http 的取值一致。
// 这里使用本地数值常量而不是 import net/http：仅需错误码/日志能力的调用方
// （例如 CLI 工具）不必把整个 net/http 包编译进二进制（实测可减少约 3.9MB）。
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

// validHTTPStatus 判断状态码是否适合作为错误响应的最终 HTTP 状态。
// 错误响应只接受 400–599：2xx/3xx 会让客户端误判为成功（3xx 还会触发
// 重定向），而 204/205/304 按 RFC 不携带响应体、无法写回 JSON body，均拒绝。
func validHTTPStatus(status int) bool {
	return status >= 400 && status <= 599
}

// Int 返回整型错误码。
func (c BizCode) Int() int {
	return int(c)
}

// String 实现 fmt.Stringer，返回错误码的数字字符串。
func (c BizCode) String() string {
	return strconv.Itoa(int(c))
}

// IsSuccess 判断是否为成功码。
func (c BizCode) IsSuccess() bool {
	return c == CodeOK
}

// IsClientError 判断是否为客户端错误（类别为 1，即 1xxxxxx）。
func (c BizCode) IsClientError() bool {
	return c >= codeClientMin && c < codeServerMin
}

// IsServerError 判断是否为服务端内部错误（类别为 2，即 2xxxxxx）。
func (c BizCode) IsServerError() bool {
	return c >= codeServerMin && c < codeDependencyMin
}

// IsDependencyError 判断是否为外部依赖错误（类别为 3，即 3xxxxxx）。
func (c BizCode) IsDependencyError() bool {
	return c >= codeDependencyMin && c < codeBusinessMin
}

// IsBusinessError 判断是否为业务规则错误（类别为 4，即 4xxxxxx）。
func (c BizCode) IsBusinessError() bool {
	return c >= codeBusinessMin && c <= codeBusinessMax
}

// builtinHTTPStatus 返回错误码的内置 HTTP 状态映射。
// Registry.HTTPStatus 会先查自定义映射，再回退到本函数。
//
// 内置错误码使用 builtinHTTPStatuses 的显式映射；未登记的错误码（包括服务自定义码）
// 按错误类别兜底：客户端/业务错误 → 400，服务端错误 → 500，外部依赖错误 → 502。
func builtinHTTPStatus(c BizCode) int {
	if c == CodeOK {
		return httpStatusOK
	}
	if status, ok := builtinHTTPStatuses[c]; ok {
		return status
	}
	switch {
	case c.IsClientError(), c.IsBusinessError():
		return httpStatusBadRequest
	case c.IsServerError():
		return httpStatusInternalServerError
	case c.IsDependencyError():
		return httpStatusBadGateway
	default:
		return httpStatusInternalServerError
	}
}
