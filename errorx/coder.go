package errorx

// BizCoder 允许底层错误自主声明对应的 BizCode。
// 任何实现了 BizCode() BizCode 的错误都可以被上层映射逻辑直接识别，
// 而不需要依赖具体的错误码常量或导入错误构造方。
type BizCoder interface {
	BizCode() BizCode
}

// ErrorCoder 允许任意技术层/基础设施错误在不依赖 errorx 包的前提下，
// 通过返回整型错误码完成解耦映射。
type ErrorCoder interface {
	ErrorCode() int
}
