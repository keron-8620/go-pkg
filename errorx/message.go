package errorx

import (
	"sync"
)

var (
	msgMu               sync.RWMutex
	customErrorMessages = make(map[BizCode]string)

	// builtinErrorMessages 保存错误码内置的默认文案。
	// 注意：错误码别名（如 CodeRecordNotFound、CodeRateLimitExceeded）不能在此重复登记，
	// 否则会因 map key 重复而编译失败；别名会直接复用规范错误码的文案。
	// #nosec G101 -- these are human-readable error messages, not credentials.
	builtinErrorMessages = map[BizCode]string{
		CodeOK: "ok",

		// 1xxxx 通用参数 / 上下文 / 安全防重放 / 认证授权
		CodeInvalidParam:           "参数校验失败",
		CodeMissingParam:           "缺少必要参数",
		CodeInvalidFormat:          "参数格式不正确",
		CodeRequestBodyTooLarge:    "请求内容超出允许大小",
		CodeUnsupportedMediaType:   "不支持的媒体类型",
		CodeValidationFailed:       "参数验证错误",
		CodeNoContext:              "上下文为空",
		CodeCanceled:               "操作已取消",
		CodeDeadlineExceeded:       "操作处理超时",
		CodeHostHeaderInvalid:      "Host头无效",
		CodeNonceNotFound:          "请求头缺少随机数",
		CodeReplayAttack:           "检测为重放攻击",
		CodeTimestampNotFound:      "请求头缺少时间戳",
		CodeTimestampInvalid:       "无效的时间戳",
		CodeTimestampExpired:       "时间戳已过期",
		CodePasswordStrengthFailed: "密码强度不足",
		CodeUnauthorized:           "未登录或登录已失效",
		CodeTokenExpired:           "登录凭证已过期",
		CodeForbidden:              "无权限访问该资源",
		CodeResourceNotFound:       "请求的资源不存在",
		CodeMethodNotAllowed:       "请求方法不允许",
		CodeRequestTimeout:         "请求超时",
		CodeResourceAlreadyExists:  "资源已存在或冲突",
		CodeTokenInvalid:           "无效的登录凭证",
		CodeMissingAuth:            "缺少认证信息",
		CodeTokenTypeMismatch:      "令牌类型不匹配",
		CodeAuthFailed:             "身份认证失败",
		CodeAccountLocked:          "账号已被锁定",
		CodeTooManyRequests:        "请求过于频繁，请稍后重试",

		// 2xxxx 系统内部错误 / 数据库系统底层异常
		CodeSystemError:                   "系统繁忙，请稍后重试",
		CodeDBError:                       "数据服务异常",
		CodeTimeout:                       "请求处理超时，请稍后重试",
		CodePanic:                         "系统发生未处理异常",
		CodeConfigError:                   "系统配置错误",
		CodeUnknown:                       "未知错误",
		CodeInvalidTransaction:            "事务处理错误",
		CodeNotImplemented:                "功能未实现",
		CodeUnsupportedRelation:           "关联关系不支持",
		CodeModelAccessibleFieldsRequired: "模型字段不可访问",
		CodeUnsupportedDriver:             "不支持的数据库驱动",
		CodeRegistered:                    "模型已注册",
		CodeDryRunModeUnsupported:         "不支持干运行模式",
		CodeInvalidDB:                     "无效的数据库连接",

		// 数据库/ORM 使用方式错误（服务端编程错误）
		CodeMissingWhereClause:   "缺少where条件",
		CodePrimaryKeyRequired:   "主键未设置",
		CodeModelValueRequired:   "模型值未设置",
		CodeSubQueryRequired:     "子查询未设置",
		CodeInvalidData:          "无效的数据",
		CodeInvalidField:         "无效的字段",
		CodeEmptySlice:           "数组不能为空",
		CodeInvalidValue:         "无效的数据类型",
		CodeInvalidValueOfLength: "关联值无效, 长度不匹配",
		CodePreloadNotAllowed:    "使用计数时不允许预加载",

		// 3xxxx 外部依赖 / 下游基础设施 / 远程连接
		CodeExternalError:         "依赖服务异常，请稍后重试",
		CodeThirdPartyError:       "第三方服务调用失败",
		CodeCacheError:            "缓存服务异常",
		CodeMQError:               "消息服务异常",
		CodeRPCError:              "下游服务调用失败",
		CodeGatewayTimeout:        "上游网关响应超时",
		CodeSSHConnectionFailed:   "SSH连接失败",
		CodeSSHKeyDeployFailed:    "SSH密钥部署失败",
		CodeWinRMConnectionFailed: "WinRM连接失败",
		CodeProtocolUnsupported:   "不支持的连接协议",

		// 4xxxx 业务逻辑受阻 / 数据库业务约束 / 文件 / 脚本 / 任务
		CodeBusinessError:           "业务处理失败",
		CodePreconditionFailed:      "业务前置条件不满足",
		CodeOperationNotAllowed:     "当前状态不允许该操作",
		CodeOptimisticLockFailed:    "数据已被修改，请刷新重试",
		CodeDataIntegrityViolation:  "数据完整性约束冲突",
		CodeDuplicatedKey:           "唯一性约束冲突",
		CodeForeignKeyViolated:      "外键约束冲突",
		CodeCheckConstraintViolated: "检查约束冲突",
	}
)

// RegisterErrorMessage 注册或覆盖单个错误码的默认提示信息（并发安全）。
// 传入空字符串表示注销该错误码的自定义文案，恢复内置默认文案。
func RegisterErrorMessage(code BizCode, msg string) {
	msgMu.Lock()
	defer msgMu.Unlock()
	if msg == "" {
		delete(customErrorMessages, code)
		return
	}
	customErrorMessages[code] = msg
}

// RegisterErrorMessages 批量注册或覆盖错误码的默认提示信息（并发安全）。
// map 中值为空字符串的条目等同于注销该错误码的自定义文案。
func RegisterErrorMessages(msgs map[BizCode]string) {
	msgMu.Lock()
	defer msgMu.Unlock()
	for code, msg := range msgs {
		if msg == "" {
			delete(customErrorMessages, code)
			continue
		}
		customErrorMessages[code] = msg
	}
}

// UnregisterErrorMessage 移除指定错误码自定义的提示信息（并发安全），恢复内置默认文案。
func UnregisterErrorMessage(code BizCode) {
	msgMu.Lock()
	defer msgMu.Unlock()
	delete(customErrorMessages, code)
}

// ResetErrorMessages 清空所有已注册的错误文案（并发安全），恢复全部内置默认文案。
func ResetErrorMessages() {
	msgMu.Lock()
	defer msgMu.Unlock()
	clear(customErrorMessages)
}

// GetErrorMessage 获取错误码对应的文案。
// 优先返回动态注册的文案，其次查找内置文案，若均未找到则返回空字符串。
func GetErrorMessage(c BizCode) string {
	msgMu.RLock()
	if msg, ok := customErrorMessages[c]; ok {
		msgMu.RUnlock()
		return msg
	}
	msgMu.RUnlock()

	if msg, ok := builtinErrorMessages[c]; ok {
		return msg
	}
	return ""
}
