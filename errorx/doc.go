package errorx

// Package errorx 提供统一的结构化业务错误码、错误类型与 HTTP 响应处理能力。
//
// 包本身不 import net/http：HTTP 状态码使用本地常量，运行时只依赖标准库，
// 便于 CLI 等场景控制二进制体积。数据库错误映射位于独立模块
// github.com/keron-8620/go-pkg/db。
//
// # Registry 与可注入配置
//
// errorx 不保存包级可变状态。错误码文案、HTTP 状态映射、logger 与自动日志开关
// 都属于 *Registry；不同业务、不同测试可以各自创建 Registry 并互不影响。
// 应用启动时创建一个（或按模块创建多个）Registry：
//
//	reg := errorx.NewRegistry(errorx.Options{
//		Messages: map[errorx.BizCode]string{
//			errorx.CodeInvalidParam: "请求参数不合法",
//		},
//		HTTPStatuses: map[errorx.BizCode]int{
//			errorx.CodeDBError: 503,
//		},
//		Logger: slog.Default(),
//	})
//
// 也可以在创建后通过 reg.RegisterErrorMessage、reg.RegisterHTTPStatus、
// reg.SetLogger、reg.SetAutoLog 动态配置。错误实例创建时会把 HTTP 状态
// 固化到自身，之后修改 Registry 不会改变已存在错误的响应状态。
// 零值 Registry 同样可用：logger 默认使用 slog.Default()，autoLog 默认开启
// （与 NewRegistry(Options{}) 一致），映射表按需惰性初始化。
//
// # 错误码分类
//
// 错误码采用 7 位数字编码 XSSSNNN，按首位数字区分错误大类，SSS 为服务号
// （000 保留给 errorx 内置错误码，001–999 由各业务服务自行划分），NNN 为序号：
//
//	0       成功
//	1xxxxxx 客户端错误（参数、认证、权限、资源不存在等），默认 HTTP 400
//	2xxxxxx 服务端内部错误（系统、数据库底层异常、数据访问层使用方式错误等），默认 HTTP 500
//	3xxxxxx 外部依赖错误（第三方服务、缓存、消息队列、远程连接等），默认 HTTP 502
//	4xxxxxx 业务规则错误（业务前置条件、数据约束冲突等），默认 HTTP 400
//
// 内置错误码的 HTTP 状态由显式映射表决定（如 1000041→404、2000041→501、
// 2000042→504、3000011→503、4000011→409）；未登记的码按上述类别默认值兜底。
// 错误分类只由 X 决定，与服务号 SSS 无关。
//
// # 核心用法
//
// 直接构造错误：
//
//	err := reg.New(errorx.CodeInvalidParam, "用户名不能为空")
//	err = reg.New(errorx.CodeResourceNotFound, "")          // 使用默认文案
//	err = reg.Errorf(errorx.CodeInvalidParam, "字段 %s 非法", "age")
//
// 包裹底层错误并保留上下文：
//
//	err := reg.Wrap(sqlErr, errorx.CodeDBError, "查询用户失败")
//	err = reg.Wrapf(sqlErr, errorx.CodeDBError, "查询用户 %s 失败", id)
//	cause 为 nil 或 typed-nil 时 Wrap/Wrapf/WrapAt 返回 nil，WithCause 返回原实例。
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
//	reg.RespondWithError(c, err)
//
//	// 中间件中兜底 panic
//	defer reg.Recover(c)
//
//	// 需要放行特定 panic 时（net/http 的 ErrAbortHandler 始终原样上抛）
//	defer reg.RecoverWithFilter(c, func(v any) bool { return v != errClientGone })
//
// # 堆栈策略
//
// 服务端错误 (2xxxxxx)、外部依赖错误 (3xxxxxx)，以及映射为 5xx 的错误码在构造时
// 自动捕获调用栈；其余客户端错误 (1xxxxxx) 与业务错误 (4xxxxxx) 不自动捕获，
// 以避免高频路径上的性能开销。
// 堆栈以 PC 列表形式保存在 *Error 上，调用 Stack() 时才解析
// 为文本；已有堆栈不会被后续 WithCause 覆盖。DisableStackCapture 打开时
// WithCause 也不再补栈（(*Error).WithStack 仍可显式补栈）。
// 栈顶帧始终是业务调用方：Registry.Wrap、Registry.WrapAt 等包内方法不会出现在栈中。
// 可通过 reg.NewWithStack、(*Error).WithStack 显式记录堆栈。
// 如需完全关闭自动抓栈，可在 Options 中设置 DisableStackCapture；显式 NewWithStack/
// ErrorfWithStack/WithStack 仍会记录堆栈。
//
// # 公开文案
//
// Error 的所有字段均未导出，通过 Code()/Msg()/Details()/PublicMsg() 读取内部状态。
// Error 只包含一个指向内部数据的未导出指针，因此把 Error 值传给 fmt/slog 时也不会
// 反射泄漏 metadata、cause 或调用栈；Error 值还提供安全的 String()。
// Msg() 用于日志与内部诊断，可以通过 WithPublicMessage 设置回给客户端的
// 公开文案。响应文案优先级为 PublicMsg() > 敏感错误固定安全文案 > 非敏感错误的 Msg()；
// 敏感错误包括 2xxxxxx、3xxxxxx、未知码与最终映射为 5xx 的错误，即使自定义成 4xx
// 也会抑制响应中的 Details（data 恒为 null），避免内部细节泄漏；但 Details()/Metadata()
// 访问器本身不做敏感判断，仍返回内部明细，请勿放入敏感数据。
// Details()/Metadata() 返回深拷贝，WithDetails/WithField/WithMetadata 也会在写入时
// 深拷贝调用方传入的容器，避免外部修改反向影响错误内部状态；克隆切片的容量会收缩
// 为 len。实现了 DeepCopier（DeepCopy() any）的值由自身决定复制方式；error 值保持
// 原样以维持 errors.Is/errors.As 身份。非敏感错误的 Details 会原样进入 JSON 响应，
// 因此必须是可 JSON 序列化的数据。
// map 的 key 同样会被深拷贝：若 key 为指针类型，克隆后的 map 无法再用原指针查到
// 条目。需要保留 key 身份的 map 请使用实现 DeepCopier 的包装类型自行控制复制策略，
// 或改用值/字符串作为 key。
// RespondWithError 与 Error.MarshalJSON 使用同一套脱敏规则（*Error 与 Error 值均可）：直接 json.Marshal
// 或 c.JSON(status, err) 同样不会输出 metadata、cause 与调用栈；非敏感错误的
// Details 会原样返回给客户端，请勿放入敏感数据。误用 CodeOK 时两者均按 CodeSystemError
// 处理，不会输出 code=0 的成功响应。
// Reclassify/ReclassifyAt 返回深克隆并按当前 Registry 重算文案与 HTTP 状态，清空旧
// PublicMsg；敏感错误改为非敏感错误时会清空 Details（Metadata 为内部诊断数据保持
// 不变），并清除 UnmarshalJSON 标记，避免内部明细随重分类进入公开响应。
// 非 *Error 的错误按顺序映射：context.Canceled / context.DeadlineExceeded 分别映射为
// 499/504；其次识别错误链上的 BizCoder（优先于 ErrorCoder）声明的业务码，CodeOK 视为
// 未声明、typed-nil 实现忽略；其余按 CodeSystemError 处理并保留原始 cause。
// RespondWithError、Recover/RecoverWithFilter 将 nil 或 typed-nil ResponseContext 视为
// 空并记录日志，不会静默丢弃错误或 panic。
// 包内日志默认使用 slog.Default()，可通过 reg.SetLogger 注入自定义 *slog.Logger。
// Recover 捕获的 panic 现场会始终写入日志，不受 reg.SetAutoLog 控制。
