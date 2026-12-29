package errorx

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
)

// Error 是 errorx 统一的结构化业务错误类型。
// 它实现了 error 接口，以及 Unwrap/Is 方法（配合标准库 errors 使用）、
// fmt.Formatter 与 slog.LogValuer；可安全地在标准库错误链
// （fmt.Errorf %w、errors.Join 等）中传递。
//
// Error 只包含一个指向内部状态 errorData 的未导出指针。这样即使调用方把
// Error 当作值传给 fmt / slog，反射也只能看到内部指针，不会泄漏 metadata、
// cause 与调用栈 PC；*Error 仍实现 nil-safe 的 Format/GoString/LogValue。
//
// 内部状态按不可变值语义使用，构造完成后通过 With* 系列方法派生新的克隆副本，
// 避免共享实例被调用方原地修改而产生数据竞争或污染。读取内部状态请使用
// Code()/Msg()/Details()/PublicMsg()/Metadata()/Stack() 方法。
//
// JSON 序列化统一通过 MarshalJSON 输出与 RespondWithError 一致的脱敏响应体；
// 无论序列化 *Error 还是 Error 值，都不会泄漏 metadata、cause 与调用栈。
type Error struct {
	data *errorData
}

// errorData 保存错误的全部内部状态。字段全部未导出，且 Error 只暴露指向它的
// 指针，避免 Error 值经 fmt/slog 反射时泄漏内部字段。
type errorData struct {
	code      BizCode
	msg       string
	status    int    // 创建时按 Registry 的映射解析并固化，避免错误跨 Registry 时状态漂移
	details   []any  // 与 HTTP 响应体中的 data 字段对应，但只由 MarshalJSON 输出
	publicMsg string // 专门面向客户端的公开文案

	metadata map[string]any
	cause    error
	// stack 保存本错误自己捕获的调用栈（PC 列表）。使用 PC 列表而非 error 包装：
	// 无需第三方堆栈库；抓栈位置可控；Wrap 只需抓一次栈，避免冗余分配。
	stack []uintptr

	// noAutoStack 记录创建该错误时 Registry 是否关闭了自动抓栈。
	// (*Error).WithCause 等 Registry 之外的补栈入口据此遵循同一开关，
	// 否则 DisableStackCapture 会被 WithCause 绕过。
	noAutoStack bool

	// fromJSON 记录错误是否由 (*Error).UnmarshalJSON 从响应体重建。响应体不含
	// status，解码错误只能按内置映射重算状态；RespondWithError 据此提示误用。
	fromJSON bool
}

// zeroErrorData 是零值 Error 的只读状态。core 永远不会写入它。
var zeroErrorData errorData

// core 返回内部状态；nil Error 或零值 Error 返回只读的 zeroErrorData。
func (e *Error) core() *errorData {
	if e == nil || e.data == nil {
		return &zeroErrorData
	}
	return e.data
}

// mutable 返回可写的内部状态；零值 Error 会先初始化 data。
func (e *Error) mutable() *errorData {
	if e.data == nil {
		e.data = &errorData{}
	}
	return e.data
}

// Code 返回业务错误码；nil 接收者返回 CodeOK。
func (e *Error) Code() BizCode {
	return e.core().code
}

// Msg 返回用于日志与内部诊断的文案；nil 接收者返回空字符串。
func (e *Error) Msg() string {
	return e.core().msg
}

// Details 返回明细数据的拷贝，避免调用方修改内部状态；nil 接收者或无明细时返回 nil。
func (e *Error) Details() []any {
	d := e.core()
	if len(d.details) == 0 {
		return nil
	}
	return cloneDetails(d.details)
}

// PublicMsg 返回专门面向客户端的公开文案；未设置或 nil 接收者时返回空字符串。
func (e *Error) PublicMsg() string {
	return e.core().publicMsg
}

// Clone 返回 *Error 的深克隆副本：metadata 与 Details 中的 map/slice 等
// 可变容器会被递归复制，避免克隆副本与原实例共享嵌套对象。
// 有意例外：结构体的未导出字段保持浅拷贝（避免破坏 time.Time 等标准库类型），
// 实现 error 的值原样保留（保持 errors.Is/errors.As 身份），实现 DeepCopier
// 的类型按其 DeepCopy 结果复制。
// 注意：map 的 key 也会被深拷贝；若 key 为指针类型，克隆后的 map 无法再用原指针
// 查到对应条目。需要保留 key 身份的 map 请使用实现 DeepCopier 的包装类型自行
// 控制复制策略，或改用值/字符串作为 key。
// 若结构体内部持有引用且需要完全隔离，请先用可导出的容器包装或实现 DeepCopier。
//
// 警告：默认反射深拷贝无法安全复制 sync.Mutex、sync.WaitGroup、atomic 等
// 含运行时状态的类型；复制它们会产生独立的锁副本，既不能保护原对象，还可能
// 在 vet 之外静默失效。此类值应实现 DeepCopier（返回新对象或保留身份），
// 或不要放进 Details/Metadata。
func Clone(err *Error) *Error {
	if err == nil {
		return nil
	}
	if err.data == nil {
		return &Error{}
	}
	d := err.data
	return &Error{data: &errorData{
		code:        d.code,
		msg:         d.msg,
		status:      d.status,
		publicMsg:   d.publicMsg,
		details:     cloneDetails(d.details),
		metadata:    cloneMetadata(d.metadata),
		cause:       d.cause,
		stack:       slices.Clone(d.stack),
		noAutoStack: d.noAutoStack,
		fromJSON:    d.fromJSON,
	}}
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.text()
}

// String 让 Error 值也拥有安全的文本表示。Error 值不实现 error 接口，
// 但 fmt 会优先使用 Stringer；这样把 Error 值传给 fmt/slog 时不会反射打印
// 内部 data 指针之外的任何内容。
func (e Error) String() string {
	d := e.core()
	if e.sensitive() {
		return fmt.Sprintf("error: code = %d", d.code)
	}
	return fmt.Sprintf("error: code = %d msg = %s", d.code, d.msg)
}

func (e *Error) text() string {
	d := e.core()
	if d.cause != nil {
		return fmt.Sprintf("error: code = %d msg = %s, cause = %v", d.code, d.msg, d.cause)
	}
	return fmt.Sprintf("error: code = %d msg = %s", d.code, d.msg)
}

// Unwrap 返回底层 cause，用于标准库 errors.Is/errors.As 的错误链遍历。
func (e *Error) Unwrap() error {
	return e.core().cause
}

// Is 实现标准库错误链匹配语义：只有当 target 为 *Error 且错误码一致时返回 true。
// target 为 typed-nil 的 *Error 时安全返回 false，不会解引用空指针。
func (e *Error) Is(target error) bool {
	if e == nil {
		return target == nil
	}
	if target == nil {
		return false
	}
	if te, ok := target.(*Error); ok {
		if te == nil {
			return false
		}
		return te.core().code == e.core().code
	}
	return false
}

// WithField 返回附加单个元数据字段的克隆副本。字段值会按 DeepCopier/error
// 约定做深拷贝（详见 WithDetails）。
func (e *Error) WithField(key string, value any) *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	d := err.mutable()
	if d.metadata == nil {
		d.metadata = make(map[string]any, 1)
	}
	d.metadata[key] = cloneAny(value)
	return err
}

// WithMetadata 返回附加一组元数据字段的克隆副本。字段值会按 DeepCopier/error
// 约定做深拷贝（详见 WithDetails）。
func (e *Error) WithMetadata(fields map[string]any) *Error {
	if e == nil {
		return nil
	}
	if len(fields) == 0 {
		return Clone(e)
	}
	err := Clone(e)
	d := err.mutable()
	if d.metadata == nil {
		d.metadata = make(map[string]any, len(fields))
	}
	for k, v := range fields {
		d.metadata[k] = cloneAny(v)
	}
	return err
}

// WithDetails 返回附加明细数据的克隆副本。明细在传入时会深拷贝，调用方后续修改
// 原容器不会影响错误内部状态；仅非敏感错误（4xx 业务/客户端错误）会通过 HTTP 响应体的
// data 字段返回，2xxxxxx/3xxxxxx、未知码与自定义 5xx 一律置为 null。
//
// 注意：4xx 的明细会原样回给客户端，请勿放入敏感数据，并且必须保证值可被
// encoding/json 序列化（不要放入 func/channel 等），否则 Web 框架渲染响应时
// 可能报错。*Error 的 %+v/slog 仍会展示明细用于日志；Error 值的 fmt 输出已脱敏。
//
// 深拷贝覆盖 map/slice/指针/数组与结构体的导出字段；结构体的未导出字段保持
// 浅拷贝（有意例外，避免破坏 time.Time 等标准库类型）。实现 error 的值原样保留，
// 以维持 errors.Is/errors.As 身份；需要自定义复制行为或避免复制内部锁等状态时，
// 实现 DeepCopier。
func (e *Error) WithDetails(details ...any) *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	d := err.mutable()
	d.details = append(d.details, cloneDetails(details)...)
	return err
}

// WithPublicMessage 设置专门面向客户端的公开文案（返回克隆副本）。
// RespondWithError 会优先使用该文案；未设置时，敏感错误使用固定的安全文案，
// 非敏感错误使用 Msg()。Msg() 仍用于日志与内部诊断，可包含更详细的信息。
func (e *Error) WithPublicMessage(message string) *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	err.mutable().publicMsg = message
	return err
}

// WithCause 为错误补充底层 cause（返回克隆副本）。
// 若 cause 为 nil 或 typed-nil（接口非 nil、底层指针为 nil），直接返回当前错误
// （不创建副本）。
// 若当前错误尚未捕获堆栈、创建它的 Registry 未关闭自动抓栈，且错误码需要堆栈
// （2xxxxxx、3xxxxxx，以及映射为 5xx 的未知码），
// 会在 WithCause 的调用方补充一次栈；已有堆栈保持不变，避免覆盖更早的现场。
// Registry 关闭 DisableStackCapture 后 WithCause 不再补栈（需要时可用 WithStack 显式补栈）。
func (e *Error) WithCause(cause error) *Error {
	if e == nil || cause == nil || isNilInterface(cause) {
		return e
	}
	err := Clone(e)
	d := err.mutable()
	if !d.noAutoStack && e.sensitive() && len(d.stack) == 0 {
		d.stack = captureStack(1)
	}
	d.cause = cause
	return err
}

// WithMessage 返回克隆并替换用于日志/诊断的文案，同时清空旧的 PublicMsg，
// 避免调用方覆盖内部文案后旧的公开文案继续生效。e 为 nil 时返回 nil。
func (e *Error) WithMessage(message string) *Error {
	if e == nil {
		return nil
	}
	cloned := Clone(e)
	d := cloned.mutable()
	d.msg = message
	d.publicMsg = ""
	return cloned
}

// WithStack 为当前错误挂载或确保包含调用栈（返回克隆的新实例）。
// 若尚未捕获堆栈则记录当前位置调用栈；已捕获时保留原栈（避免丢失更早的现场）。
func (e *Error) WithStack() *Error {
	if e == nil {
		return nil
	}
	err := Clone(e)
	d := err.mutable()
	if len(d.stack) == 0 {
		d.stack = captureStack(1)
	}
	return err
}

// Stack 返回当前错误捕获的调用栈帧文本（若无则返回空字符串）。
// 返回值仅包含栈帧本身（函数名与文件:行号），不包含错误消息；错误消息请使用 Error()。
func (e *Error) Stack() string {
	return stackTextFromPCs(e.core().stack)
}

// Metadata 返回元数据字段的拷贝，避免调用方修改内部状态。
func (e *Error) Metadata() map[string]any {
	d := e.core()
	if len(d.metadata) == 0 {
		return nil
	}
	return cloneMetadata(d.metadata)
}

// GoString 实现 fmt.GoStringer，返回不含内部状态的构造函数表达式。
//
// 输出使用 errorx.NewRegistry(errorx.Options{}).New(...)，可按需追加 WithDetails/WithPublicMessage；不会暴露
// metadata、cause 与调用栈 PC（这些内容应通过 LogValue/Format %+v 查看）。
// 敏感错误（2xxxxxx、3xxxxxx、未知码与映射为 5xx 的错误）不会输出 Details，
// 避免明细随 %#v 进入日志/字符串。
func (e *Error) GoString() string {
	if e == nil {
		return "(*errorx.Error)(nil)"
	}
	d := e.core()
	displayMsg := d.msg
	if e.sensitive() {
		// 敏感错误的 Msg 可能包含 SQL、下游地址等内部信息，%#v 只展示码的
		// 内置/类别兜底文案（未知码的内置文案为空）。
		displayMsg = builtinMessage(d.code)
		if displayMsg == "" {
			displayMsg = fallbackMessage(d.code, e.HTTPStatus())
		}
	}
	out := fmt.Sprintf("errorx.NewRegistry(errorx.Options{}).New(errorx.BizCode(%d), %q)", int(d.code), displayMsg)
	if len(d.details) > 0 && !e.sensitive() {
		parts := make([]string, 0, len(d.details))
		for _, v := range d.details {
			parts = append(parts, fmt.Sprintf("%#v", v))
		}
		out += ".WithDetails(" + strings.Join(parts, ", ") + ")"
	}
	if d.publicMsg != "" {
		out += fmt.Sprintf(".WithPublicMessage(%q)", d.publicMsg)
	}
	return out
}

// sensitive 判断错误是否属于“响应/格式化时必须隐藏内部文案与明细”的类别。
// 判断依据是错误码类别与映射后的 HTTP 状态，而不是最终写回的状态：
// 即使调用方把 2xxxxxx/3xxxxxx 错误自定义映射为 4xx，也不能因此泄漏内部信息。
func (e *Error) sensitive() bool {
	d := e.core()
	return sensitiveCode(d.code, e.HTTPStatus())
}

// HTTPStatus 返回错误创建时由 Registry 解析并固化的 HTTP 状态码。
// 固化而不是每次查询 Registry，保证同一个错误在响应、JSON、日志中的状态一致；
// 零值 Error 回退到内置默认映射。
func (e *Error) HTTPStatus() int {
	d := e.core()
	if d.status != 0 {
		return d.status
	}
	return builtinHTTPStatus(d.code)
}

// sensitiveCode 判断错误码与最终状态是否属于必须隐藏内部文案/明细的类别。
func sensitiveCode(code BizCode, status int) bool {
	if code.IsServerError() || code.IsDependencyError() {
		return true
	}
	if status >= httpStatusInternalServerError {
		return true
	}
	// 未知码（不在 1xxxxxx–4xxxxxx 内）默认按内部错误处理：即使被自定义映射成 4xx，
	// 也不应把 Msg/Details 当作客户端可见信息。
	return code != CodeOK && !code.IsClientError() && !code.IsBusinessError()
}

// Format 实现 fmt.Formatter。
//
// 支持的动词：
//   - %s/%q/%v：错误文本；支持宽度与精度（如 %-40s、%.20s）；
//   - %+v：详细信息（code/msg/cause/stack），忽略宽度与精度；
//   - %#v：Go 语法风格的结构体表示（不含 metadata/cause/stack）；nil 指针输出 (*errorx.Error)(nil)；
//   - %d/%b/%o/%O/%x/%X：业务错误码；支持宽度、精度与标志（如 %05d）。
//     整数动词仅在 *Error 上生效：Error 值没有 Format 方法，%d 会按普通结构体
//     输出内部指针，需要错误码时请使用 Code() 或先取 *Error。
//
// nil 指针在文本动词下统一输出 "<nil>"。
func (e *Error) Format(s fmt.State, verb rune) {
	if e == nil {
		switch verb {
		case 'v':
			if s.Flag('#') {
				_, _ = fmt.Fprint(s, "(*errorx.Error)(nil)")
				return
			}
			_, _ = fmt.Fprint(s, "<nil>")
		case 's':
			_, _ = fmt.Fprint(s, "<nil>")
		case 'q':
			_, _ = fmt.Fprintf(s, "%q", "<nil>")
		default:
			_, _ = fmt.Fprintf(s, "%%!%c(*errorx.Error=<nil>)", verb)
		}
		return
	}

	d := e.core()
	switch verb {
	case 'd', 'b', 'o', 'O', 'x', 'X':
		formatVerb(s, verb, int(d.code))
	case 'v':
		switch {
		case s.Flag('#'):
			// 走 GoString，避免直接打印未导出字段（metadata/cause/stack PC）。
			_, _ = fmt.Fprint(s, e.GoString())
		case s.Flag('+'):
			_, _ = fmt.Fprintf(s, "error: code = %d msg = %s\n", d.code, d.msg)
			if d.publicMsg != "" {
				_, _ = fmt.Fprintf(s, "public_msg: %s\n", d.publicMsg)
			}
			if len(d.details) > 0 {
				_, _ = fmt.Fprintf(s, "details: %v\n", d.details)
			}
			if len(d.metadata) > 0 {
				_, _ = fmt.Fprintf(s, "metadata: %v\n", d.metadata)
			}
			// 仅打印 cause 的文本（若 cause 自带堆栈由 cause 的 Formatter 负责），
			// 然后打印本错误自己捕获的栈帧；不会重复打印 Msg。
			if d.cause != nil {
				_, _ = fmt.Fprintf(s, "%+v\n", d.cause)
			}
			if stackText := stackTextFromPCs(d.stack); stackText != "" {
				_, _ = fmt.Fprint(s, stackText)
			}
		default:
			formatVerb(s, 's', e.Error())
		}
	case 's':
		formatVerb(s, 's', e.Error())
	case 'q':
		formatVerb(s, 'q', e.Error())
	default:
		_, _ = fmt.Fprintf(s, "%%!%c(errorx.Error=%s)", verb, e.Error())
	}
}

// formatVerb 按调用方传入的格式修饰（flags/width/precision）输出一个标量值。
// 仅用于 string/int 等不实现 fmt.Formatter 的值，因此不会递归进入 Error.Format。
func formatVerb(s fmt.State, verb rune, value any) {
	var b strings.Builder
	b.WriteByte('%')
	for _, flag := range []byte{'+', '-', '#', '0', ' '} {
		if s.Flag(int(flag)) {
			b.WriteByte(flag)
		}
	}
	if width, ok := s.Width(); ok {
		b.WriteString(strconv.Itoa(width))
	}
	if precision, ok := s.Precision(); ok {
		b.WriteByte('.')
		b.WriteString(strconv.Itoa(precision))
	}
	b.WriteRune(verb)
	_, _ = fmt.Fprintf(s, b.String(), value)
}

// LogValue 实现 slog.LogValuer，输出结构化的 code/msg/data/metadata/cause/stack 属性。
// cause 与 stack 内容互不重复：cause 仅含错误消息，stack 仅含调用栈帧。
//
// 为隔离自定义 handler 与内部状态，details/metadata 非空时每次调用都会深拷贝；
// 高频日志路径上过大的明细会带来额外分配，建议控制明细体积。
func (e *Error) LogValue() slog.Value {
	if e == nil {
		return slog.Value{}
	}
	d := e.core()
	attrs := []slog.Attr{
		slog.Int("code", int(d.code)),
		slog.String("msg", d.msg),
	}
	if d.publicMsg != "" {
		attrs = append(attrs, slog.String("public_msg", d.publicMsg))
	}
	// 传拷贝而非内部 map/slice：slog handler 可能在异步处理时读取/修改属性，
	// 共享内部状态会破坏错误实例的不可变语义。
	if len(d.details) > 0 {
		attrs = append(attrs, slog.Any("data", cloneDetails(d.details)))
	}
	if len(d.metadata) > 0 {
		attrs = append(attrs, slog.Any("metadata", cloneMetadata(d.metadata)))
	}
	// cause 可能是 typed-nil（接口非 nil、底层指针为 nil）。直接调用
	// Error() 会解引用空指针并 panic，日志路径不应让进程崩溃。
	if d.cause != nil && !isNilInterface(d.cause) {
		attrs = append(attrs, slog.String("cause", d.cause.Error()))
	}
	if stack := stackTextFromPCs(d.stack); stack != "" {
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
	var target *Error
	if errors.As(err, &target) {
		return target, target != nil
	}
	return nil, false
}

// maxErrorChainDepth 限制错误链遍历深度（含当前节点），防御异常 Unwrap 实现
// （如返回自身的循环链）造成的无限递归/无限循环。
const maxErrorChainDepth = 64

// maxErrorChainNodes 限制一次遍历访问的节点总数（含多分支展开），防止
// Unwrap() []error 的分支重复展开导致指数级时间/内存开销。
const maxErrorChainNodes = 256

// IsCode 判断 err 的错误链中是否包含指定业务错误码。
//
// 常见路径直接沿 Unwrap() error / Unwrap() []error 链遍历并比较 Code，
// 不构造临时错误、不产生堆分配，适合中间件等高频路径；
// 可穿透 fmt.Errorf("%w")、errors.Join 与嵌套 *Error 包装。
//
// 若链上存在实现了自定义 Is(error) bool 的非 *Error 错误（例如第三方错误类型
// 只通过 Is 暴露语义），则回退到 errors.Is 进行语义匹配；该慢路径会有一次临时
// 目标构造，但仅在链上确实存在自定义 Is 时触发。
//
// 遍历深度上限为 maxErrorChainDepth，且总访问节点数上限为 maxErrorChainNodes
// （防止多分支 Unwrap 呈指数级展开）；超限的异常链会被截断并直接返回 false，
// 避免恶意/错误的 Unwrap 实现导致调用方挂死或耗尽资源。
func IsCode(err error, code BizCode) bool {
	original := err
	budget := maxErrorChainNodes
	found, hasCustomIs, truncated := walkBizCode(err, code, 0, &budget)
	if found {
		return true
	}
	if truncated || !hasCustomIs {
		return false
	}
	return errors.Is(original, &Error{data: &errorData{code: code}})
}

// walkBizCode 沿错误链快速查找指定业务码，并记录链上是否存在自定义 Is 实现
// 以及是否因超过深度或节点数上限而截断。budget 是本次遍历共享的剩余节点预算。
func walkBizCode(err error, code BizCode, depth int, budget *int) (found, hasCustomIs, truncated bool) {
	for err != nil {
		if depth >= maxErrorChainDepth || *budget <= 0 {
			return false, hasCustomIs, true
		}
		*budget = *budget - 1
		if e, ok := err.(*Error); ok {
			if e == nil {
				return false, hasCustomIs, truncated
			}
			if e.core().code == code {
				return true, hasCustomIs, truncated
			}
			err = e.core().cause
			depth++
			continue
		}
		if _, ok := err.(interface{ Is(error) bool }); ok {
			hasCustomIs = true
		}
		if multi, ok := err.(interface{ Unwrap() []error }); ok {
			for _, child := range multi.Unwrap() {
				childFound, childHasIs, childTruncated := walkBizCode(child, code, depth+1, budget)
				hasCustomIs = hasCustomIs || childHasIs
				truncated = truncated || childTruncated
				if childFound {
					return true, hasCustomIs, truncated
				}
			}
			return false, hasCustomIs, truncated
		}
		if single, ok := err.(interface{ Unwrap() error }); ok {
			err = single.Unwrap()
			depth++
			continue
		}
		return false, hasCustomIs, truncated
	}
	return false, hasCustomIs, truncated
}

// Codes 返回错误链中出现的所有业务错误码（按出现顺序去重）。
// 与 FromError 只返回最外层 *Error 不同，Codes 可完整枚举 errors.Join
// 或嵌套包装中的全部业务错误码。
//
// 遍历深度上限为 maxErrorChainDepth，总访问节点数上限为 maxErrorChainNodes；
// 异常的循环链或多分支指数展开会被截断而不会挂死/耗尽资源。
func Codes(err error) []BizCode {
	var codes []BizCode
	budget := maxErrorChainNodes
	var walk func(error, int) bool
	walk = func(err error, depth int) bool {
		for err != nil {
			if depth >= maxErrorChainDepth || budget <= 0 {
				return true
			}
			budget--
			if e, ok := err.(*Error); ok {
				if e == nil {
					return false
				}
				if !slices.Contains(codes, e.core().code) {
					codes = append(codes, e.core().code)
				}
				err = e.core().cause
				depth++
				continue
			}
			if multi, ok := err.(interface{ Unwrap() []error }); ok {
				for _, child := range multi.Unwrap() {
					if walk(child, depth+1) {
						return true
					}
				}
				return false
			}
			if single, ok := err.(interface{ Unwrap() error }); ok {
				err = single.Unwrap()
				depth++
				continue
			}
			return false
		}
		return false
	}
	walk(err, 0)
	return codes
}
