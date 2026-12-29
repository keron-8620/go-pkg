package errorx

import "errors"

// BizCoder 允许底层错误自主声明对应的 BizCode。
// 任何实现了 BizCode() BizCode 的错误都可以被上层映射逻辑直接识别，
// 而不需要依赖具体的错误码常量或导入错误构造方。
// (*Registry).RespondWithError 在错误链中没有 *Error、且不属于 context 错误时
// 会识别该接口（优先于 ErrorCoder）；声明 CodeOK 视为未声明。
type BizCoder interface {
	BizCode() BizCode
}

// ErrorCoder 允许任意技术层/基础设施错误在不依赖 errorx 包的前提下，
// 通过返回整型错误码完成解耦映射。
// 同样的识别发生在 (*Registry).RespondWithError 的兜底映射路径；BizCoder 优先，
// ErrorCode() 返回 0（CodeOK）视为未声明。typed-nil 实现会被忽略。
type ErrorCoder interface {
	ErrorCode() int
}

// errorFromCoderNoStack 按 BizCoder > ErrorCoder 的顺序从错误链中提取声明的
// 业务错误码，构造不抓栈的 *Error 并保留原始 cause。
func (r *Registry) errorFromCoderNoStack(cause error) (*Error, bool) {
	var bizCoder BizCoder
	if errors.As(cause, &bizCoder) && !isNilInterface(bizCoder) {
		if code := bizCoder.BizCode(); code != CodeOK {
			rErr := r.newErrorNoStack(code, "")
			rErr.data.cause = cause
			return rErr, true
		}
	}
	var errCoder ErrorCoder
	if errors.As(cause, &errCoder) && !isNilInterface(errCoder) {
		if code := BizCode(errCoder.ErrorCode()); code != CodeOK {
			rErr := r.newErrorNoStack(code, "")
			rErr.data.cause = cause
			return rErr, true
		}
	}
	return nil, false
}
