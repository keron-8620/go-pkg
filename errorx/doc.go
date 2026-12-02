package errorx

// Package errorx 提供统一的结构化业务错误码、错误类型、数据库错误映射与 HTTP 响应处理能力。
//
// # 错误码分类
//
// 错误码采用 5 位数字编码，按首位数字区分错误大类：
//
//	0     成功
//	1xxxx 客户端错误（参数、认证、权限、资源不存在等，映射 HTTP 4xx）
//	2xxxx 服务端内部错误（系统、数据库底层异常等，映射 HTTP 5xx）
//	3xxxx 外部依赖错误（第三方服务、缓存、消息队列、远程连接等，映射 HTTP 502/503/504）
//	4xxxx 业务规则错误（业务前置条件、数据约束冲突等，映射 HTTP 400/404/409/412/422）
//
// # 核心用法
//
// 直接构造错误：
//
//	err := errorx.New(errorx.CodeInvalidParam, "用户名不能为空")
//	err = errorx.CodeResourceNotFound.Error()             // 使用默认文案
//	err = errorx.CodeInvalidParam.Errorf("字段 %s 非法", "age")
//
// 包裹底层错误并保留上下文：
//
//	err := errorx.Wrap(sqlErr, errorx.CodeDBError, "查询用户失败")
//
// 判断与提取错误码：
//
//	if errorx.IsCode(err, errorx.CodeResourceNotFound) {
//		// 资源不存在
//	}
//	codes := errorx.Codes(err)          // 错误链中的全部业务错误码（去重）
//	bizErr, ok := errorx.FromError(err) // 最外层的业务错误
//
// Web 响应：
//
//	// handler 中写回错误响应
//	errorx.RespondWithError(c, err)
//
//	// 中间件中兜底 panic
//	defer errorx.Recover(c)
//
// # 堆栈策略
//
// 服务端错误 (2xxxx) 与外部依赖错误 (3xxxx) 在构造时自动捕获调用栈；
// 客户端错误 (1xxxx) 与业务错误 (4xxxx) 不自动捕获，以避免高频路径上的性能开销。
// 可通过 NewWithStack、(*Error).WithStack 或 BizCode.ErrorWithStack 显式记录堆栈。
