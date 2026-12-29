package db

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"

	"github.com/keron-8620/go-pkg/errorx"
)

// DBErrorMapper 是自定义的数据库错误映射函数，可通过 NewRegistry 注入。
//
// 返回 (code, true) 表示命中并映射为该业务错误码；code 为 0 或 ok=false 时继续
// 尝试后续 mapper 与内置规则。mapper 在 BizCoder/ErrorCoder 与内置的
// database/sql、常见 ORM 文案、驱动特征规则之前执行，可用于适配新方言/新驱动版本。
// 该钩子只作用于 Registry.FromDBError 与 Registry.IsDBErrorCode；包级的
// IsRecordNotFound 等判断函数不读取 Registry，仍只使用内置规则。
//
// mapper 可能被并发请求同时调用，必须并发安全且无状态；mapper 内 panic 会向上传播
// （不会被吞掉），如需容错请在 mapper 内部自行处理。
type DBErrorMapper func(err error) (errorx.BizCode, bool)

// Registry 是 db 包的错误映射入口：内嵌的 *errorx.Registry 负责错误码文案、
// HTTP 状态与错误构造，自身持有数据库专用的 DBErrorMapper 列表。
//
// 应用可以在启动阶段通过 NewRegistry 创建带自定义 mapper 的实例并替换
// DBRegistry；也可以直接调用内嵌 Registry 的 RegisterErrorMessage /
// RegisterHTTPStatus 定制诊断文案与状态。Registry 的注册方法并发安全，但替换
// DBRegistry 变量不是，必须在开始处理请求之前完成。
type Registry struct {
	*errorx.Registry
	mappers []DBErrorMapper
}

// NewRegistry 创建同时承载通用错误配置与数据库错误 mapper 的 Registry。
// opts 与 mappers 都会被复制，调用方后续修改不会影响 Registry。
//
// NewRegistry 会在调用方 mapper 之后追加一个内置 mapper，把包装
// ErrInvalidListOption 的错误（分页/过滤/排序输入校验失败）映射为
// errorx.CodeInvalidParam（HTTP 400），避免落入 CodeDBError（HTTP 500）。
// 调用方 mapper 先执行，因此可以覆盖该默认行为。
func NewRegistry(opts errorx.Options, mappers ...DBErrorMapper) *Registry {
	mappers = append([]DBErrorMapper(nil), mappers...)
	mappers = append(mappers, mapInvalidListOption)
	return &Registry{
		Registry: errorx.NewRegistry(opts),
		mappers:  mappers,
	}
}

// mapInvalidListOption 把客户端列表参数校验错误归类为参数错误（HTTP 400）。
// 它排在用户 mapper 之后，后者可以接管或覆盖该映射。
func mapInvalidListOption(err error) (errorx.BizCode, bool) {
	if errors.Is(err, ErrInvalidListOption) {
		return errorx.CodeInvalidParam, true
	}
	return 0, false
}

// DBRegistry 是 db 包创建业务错误时使用的 Registry。
var DBRegistry = NewRegistry(errorx.Options{})

// 数据库层哨兵错误。
//
// 哨兵错误的语义由 errorx.BizCode 决定，只用于 errors.Is 分类判断：
//
//	if errors.Is(err, db.ErrRecordNotFound) {
//	    // 记录不存在
//	}
//
// errorx.Error.Is 比较的是错误码，因此任何被 MapError 映射为同一错误码的错误
// 都会命中对应哨兵，不要求是同一个错误实例。哨兵错误的文案取 DBRegistry 的
// 默认文案，和 MapError 产出的错误保持一致；需要调整时请使用
// DBRegistry.RegisterErrorMessage。
//
// 哨兵在包初始化时创建，仅用于分类，不建议直接返回给调用方；需要携带底层
// 原因或调用栈时请使用 MapError 或 DBRegistry.Wrap。
var (
	// ErrRecordNotFound 表示查询没有命中任何记录（sql.ErrNoRows 等）。
	ErrRecordNotFound = DBRegistry.New(errorx.CodeResourceNotFound, "")

	// ErrDatabase 表示未被更具体错误码识别的数据库错误，属于兜底分类。
	ErrDatabase = DBRegistry.New(errorx.CodeDBError, "")

	// ErrInvalidTransaction 表示事务已经结束或状态非法。
	ErrInvalidTransaction = DBRegistry.New(errorx.CodeInvalidTransaction, "")

	// ErrInvalidDB 表示数据库连接不可用（例如连接池已关闭）。
	ErrInvalidDB = DBRegistry.New(errorx.CodeInvalidDB, "")

	// ErrNotImplemented 表示驱动或 ORM 不支持请求的能力。
	ErrNotImplemented = DBRegistry.New(errorx.CodeNotImplemented, "")

	// ErrUnsupportedRelation 表示关联关系类型不受支持。
	ErrUnsupportedRelation = DBRegistry.New(errorx.CodeUnsupportedRelation, "")

	// ErrUnsupportedDriver 表示数据库驱动类型不受支持。
	ErrUnsupportedDriver = DBRegistry.New(errorx.CodeUnsupportedDriver, "")

	// ErrRegistered 表示模型已经注册，不能重复注册。
	ErrRegistered = DBRegistry.New(errorx.CodeRegistered, "")

	// ErrDryRunModeUnsupported 表示当前操作不支持干运行模式。
	ErrDryRunModeUnsupported = DBRegistry.New(errorx.CodeDryRunModeUnsupported, "")

	// ErrModelAccessibleFieldsRequired 表示模型没有可访问字段。
	ErrModelAccessibleFieldsRequired = DBRegistry.New(errorx.CodeModelAccessibleFieldsRequired, "")

	// ErrModelValueRequired 表示 ORM 操作缺少模型值。
	ErrModelValueRequired = DBRegistry.New(errorx.CodeModelValueRequired, "")

	// ErrMissingWhereClause 表示批量更新/删除缺少 WHERE 条件。
	ErrMissingWhereClause = DBRegistry.New(errorx.CodeMissingWhereClause, "")

	// ErrPrimaryKeyRequired 表示更新/删除缺少主键。
	ErrPrimaryKeyRequired = DBRegistry.New(errorx.CodePrimaryKeyRequired, "")

	// ErrSubQueryRequired 表示操作缺少子查询。
	ErrSubQueryRequired = DBRegistry.New(errorx.CodeSubQueryRequired, "")

	// ErrInvalidData 表示传入的数据格式不被支持。
	ErrInvalidData = DBRegistry.New(errorx.CodeInvalidData, "")

	// ErrInvalidField 表示查询或更新引用了无效字段。
	ErrInvalidField = DBRegistry.New(errorx.CodeInvalidField, "")

	// ErrEmptySlice 表示批量操作收到空切片。
	ErrEmptySlice = DBRegistry.New(errorx.CodeEmptySlice, "")

	// ErrInvalidValue 表示参数类型非法（例如需要结构体或切片指针）。
	ErrInvalidValue = DBRegistry.New(errorx.CodeInvalidValue, "")

	// ErrInvalidValueOfLength 表示关联值的数量不匹配。
	ErrInvalidValueOfLength = DBRegistry.New(errorx.CodeInvalidValueOfLength, "")

	// ErrPreloadNotAllowed 表示 Count 操作不允许预加载。
	ErrPreloadNotAllowed = DBRegistry.New(errorx.CodePreloadNotAllowed, "")

	// ErrDuplicatedKey 表示唯一键冲突。
	ErrDuplicatedKey = DBRegistry.New(errorx.CodeDuplicatedKey, "")

	// ErrForeignKeyViolated 表示外键约束冲突。
	ErrForeignKeyViolated = DBRegistry.New(errorx.CodeForeignKeyViolated, "")

	// ErrCheckConstraintViolated 表示检查约束冲突。
	ErrCheckConstraintViolated = DBRegistry.New(errorx.CodeCheckConstraintViolated, "")
)

// FromDBError 将底层持久化层（database/sql、驱动、ORM 或自定义仓储等）返回的
// 原始错误映射为具备明确语义的业务 *errorx.Error。
//
// 映射规则：
//   - 若 err 为 nil 或 typed-nil（如 (*MyError)(nil)），直接返回 nil；
//   - 若错误链中已存在 *errorx.Error，返回链中第一个（最外层）*errorx.Error；
//     非 errorx 包装层的文本不会保留（若提供了非空 msg[0]，则更新并返回克隆后
//     的 *errorx.Error，同时清空旧 PublicMsg()，避免覆盖后的内部文案继续作为
//     公开文案返回）；
//   - 若 *errorx.Error 的 Code() 返回 CodeOK，按误用处理，归一为
//     CodeSystemError（500）并补栈；
//   - 若 Registry 的 mapper 返回 (非零码, true)，立即采用该码；所有 mapper
//     都未命中时才继续后续内置规则；
//   - 若 err 实现了 errorx.BizCoder 或 errorx.ErrorCoder 接口，优先映射为其
//     声明的业务错误码；
//   - 若 err 为 context.Canceled 或 context.DeadlineExceeded，分别映射为
//     CodeCanceled 和 CodeDeadlineExceeded；
//   - 若 err 匹配已知的 database/sql 错误、常见 ORM 文案或数据库约束错误，
//     映射为相应的业务错误码（如 CodeResourceNotFound, CodeDuplicatedKey 等）；
//   - 其他未识别的数据库底层错误，统一映射为 CodeDBError（数据服务异常）；
//   - 原始 err 会挂载为 cause；FromDBError 新建的错误（服务端 2xxxxxx / 外部依赖
//     3xxxxxx）会额外附带调用栈，栈顶帧指向 FromDBError 的调用方；
//   - 错误链中已存在的 *errorx.Error 保留其原有栈（没有栈时也不会补栈），避免
//     改变调用方错误实例的身份与更早的现场；CodeOK 归一为 CodeSystemError 的
//     分支例外，会按需补栈。
//
// msg 为可选的覆盖文案：仅使用第一个参数 msg[0]；为空串或未传入时使用映射错误码
// 的默认文案，多余参数会被忽略。
//
//go:noinline
func (r *Registry) FromDBError(err error, msg ...string) *errorx.Error {
	return r.fromDBError(err, msg, 0)
}

// fromDBError is the shared implementation behind FromDBError and MapError.
// extraSkip accounts for intermediate frames (mapViaRegistry) so the captured
// stack still starts at the caller of the exported mapping function.
//
//go:noinline
func (r *Registry) fromDBError(err error, msg []string, extraSkip int) *errorx.Error {
	// typed-nil（接口非 nil、底层指针为 nil）按无错误处理：否则会被映射成
	// CodeDBError，并携带一个 Unwrap() 非 nil 的空错误作为 cause。
	if err == nil || isNilInterface(err) {
		return nil
	}

	// 1. 若已经是 *errorx.Error，保留或覆盖文案
	if e, ok := errorx.FromError(err); ok {
		if e.Code() == errorx.CodeOK {
			// CodeOK 不是错误：归一为服务端错误，避免 FromDBError 返回成功码。
			// ReclassifyAt 会多捕获一层自身帧；MapError 路径还隔着
			// mapViaRegistry 与 MapError 两帧，因此每个 extraSkip 补两帧。
			e = r.ReclassifyAt(e, errorx.CodeSystemError, 1+2*extraSkip)
		}
		if len(msg) > 0 && msg[0] != "" {
			return e.WithMessage(msg[0])
		}
		return e
	}

	// 2. 匹配具体错误码（Registry 自定义 mapper 优先）
	code := r.mapDBErrorToCode(err)

	// 3. 构建 *Error（WrapAt 按错误码决定是否抓栈，栈顶帧指向 FromDBError 的调用方）
	var customMsg string
	if len(msg) > 0 {
		customMsg = msg[0]
	}
	return r.WrapAt(err, code, customMsg, 2+extraSkip)
}

// MapError 将数据库驱动、database/sql 与 ORM 返回的底层错误映射为 errorx
// 业务错误。
//
// 映射由 DBRegistry.FromDBError 完成，覆盖以下场景：
//   - nil 与 typed-nil：返回 nil；
//   - 错误链中已经包含 *errorx.Error：原样返回，保留调用方用 %w 附加的
//     上下文，不重复包装；
//   - context.Canceled / context.DeadlineExceeded：映射为取消/超时错误码，
//     同时保留原始错误作为 cause，errors.Is 仍可命中 context 哨兵；
//   - sql.ErrNoRows、sql.ErrTxDone、sql.ErrConnDone：映射为记录不存在/
//     事务非法/连接不可用；
//   - 常见 ORM 文案与驱动文本（唯一键、外键、检查约束、连接失败等）；
//   - 无法识别的错误：映射为 CodeDBError。
//
// 未被内置规则覆盖的方言错误，可以在启动阶段替换 DBRegistry 并注入
// NewRegistry(errorx.Options{}, mapper...)，或者先包装成实现
// errorx.BizCoder / errorx.ErrorCoder 的错误。
//
//go:noinline
func MapError(err error) error {
	if err == nil {
		return nil
	}

	// 已经带有 errorx 错误码时直接返回原错误：FromDBError 会取出错误链中
	// 最外层的 *errorx.Error 并丢弃它外层的包装，导致 MapError 之前的
	// 上下文（例如操作名）丢失。CodeOK 不是真正的错误，仍交给 FromDBError
	// 归一化为 CodeSystemError。
	if e, ok := errorx.FromError(err); ok {
		if e.Code() == errorx.CodeOK {
			return mapViaRegistry(err, 1)
		}
		return err
	}

	return mapViaRegistry(err, 1)
}

// mapViaRegistry 调用 DBRegistry.FromDBError，并把 typed-nil 的 *errorx.Error
// 归一为真正的 nil 接口。直接返回 *errorx.Error 类型的 nil 会得到一个非 nil
// 的 error 接口，调用方因此误判为“发生了错误”。
// extraSkip 用于跳过 MapError 的中间调用帧，保证捕获栈顶仍是业务调用方。
func mapViaRegistry(err error, extraSkip int) error {
	mapped := DBRegistry.fromDBError(err, nil, extraSkip)
	if mapped == nil {
		return nil
	}
	return mapped
}

// IsRecordNotFound 判断错误是否表示记录不存在。除已完成映射的 errorx 错误
// 外，也直接识别 sql.ErrNoRows、常见 ORM 文案与驱动文本，因此可以用于尚未
// 调用 MapError 的原始错误。
func IsRecordNotFound(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeResourceNotFound)
}

// IsDuplicatedKey 判断错误是否表示唯一键冲突。
func IsDuplicatedKey(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeDuplicatedKey)
}

// IsForeignKeyViolated 判断错误是否表示外键约束冲突。
func IsForeignKeyViolated(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeForeignKeyViolated)
}

// IsCheckConstraintViolated 判断错误是否表示检查约束冲突。
func IsCheckConstraintViolated(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeCheckConstraintViolated)
}

// IsMissingWhereClause 判断错误是否表示批量操作缺少 WHERE 条件。
func IsMissingWhereClause(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeMissingWhereClause)
}

// IsInvalidTransaction 判断错误是否表示事务状态非法。
func IsInvalidTransaction(err error) bool {
	return DBRegistry.IsDBErrorCode(err, errorx.CodeInvalidTransaction)
}

// IsDBErrorCode 是 Registry 作用域的数据库错误判断：与包级 IsRecordNotFound 等
// 辅助函数不同，它先执行该 Registry 的 DBErrorMapper，再回退到内置映射规则，
// 因此能识别自定义 mapper 接管的方言错误。code 可为任意业务错误码。
// 注意：若 err 已包含 *errorx.Error，则只比较最外层 Code()，不会执行
// DBErrorMapper；需要 mapper 语义时请传入原始数据库错误。
func (r *Registry) IsDBErrorCode(err error, code errorx.BizCode) bool {
	if e, ok := errorx.FromError(err); ok {
		// FromDBError 对已有的 *errorx.Error 原样返回，不会被 mapper 改写错误码；
		// 这里保持同样的语义，避免 mapper 宣称一个与实例不符的码。
		return e.Code() == code
	}
	return matchesDBErrorCodeWith(r.mapDBErrorToCode, err, code)
}

// matchesDBErrorCodeWith 使用给定映射函数执行数据库错误判断。
func matchesDBErrorCodeWith(mapper func(error) errorx.BizCode, err error, code errorx.BizCode) bool {
	if err == nil {
		return false
	}
	// 已包含 *errorx.Error 时只比较它的 Code()，与 Registry.IsDBErrorCode 和
	// FromDBError（不覆盖已有 *errorx.Error 的码）保持一致。否则
	// Wrap(errors.New("record not found"), CodeDBError) 会被文本兜底误判为 404。
	if e, ok := errorx.FromError(err); ok {
		return e.Code() == code
	}
	if errorx.IsCode(err, code) {
		return true
	}
	if matchCustomErrorCode(err) == code {
		return true
	}
	return mapper(err) == code
}

// matchCustomErrorCode 尝试从实现了 errorx.BizCoder 或 errorx.ErrorCoder 接口的
// 底层错误中提取错误码。
func matchCustomErrorCode(err error) errorx.BizCode {
	var bc errorx.BizCoder
	if errors.As(err, &bc) && !isNilInterface(bc) {
		if code := bc.BizCode(); code != 0 {
			return code
		}
	}
	var ec errorx.ErrorCoder
	if errors.As(err, &ec) && !isNilInterface(ec) {
		if code := errorx.BizCode(ec.ErrorCode()); code != 0 {
			return code
		}
	}
	return 0
}

// isNilInterface 判断接口值是否为 typed-nil（接口本身非 nil，但底层指针为 nil）。
// 直接对 typed-nil 调用 BizCode()/ErrorCode() 会 panic；这类错误应视为未声明码。
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// mapDBErrorToCode 先应用 Registry 自定义 mapper，未命中时回退内置映射。
func (r *Registry) mapDBErrorToCode(err error) errorx.BizCode {
	for _, mapper := range r.mappers {
		if mapper == nil {
			continue
		}
		if code, ok := mapper(err); ok && code != 0 {
			return code
		}
	}
	return mapDBErrorToCode(err)
}

// mapDBErrorToCode 将底层数据库/ORM错误映射为对应的 BizCode。
func mapDBErrorToCode(err error) errorx.BizCode {
	// 0. 优先识别实现了 BizCoder 或 ErrorCoder 的自定义数据层错误（解耦 Data 层错误体系）
	if code := matchCustomErrorCode(err); code != 0 {
		return code
	}

	// 1. 上下文异常优先识别
	if errors.Is(err, context.Canceled) {
		return errorx.CodeCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errorx.CodeDeadlineExceeded
	}

	// 2. database/sql 标准错误
	if errors.Is(err, sql.ErrNoRows) {
		return errorx.CodeResourceNotFound
	}
	if errors.Is(err, sql.ErrTxDone) {
		return errorx.CodeInvalidTransaction
	}
	if errors.Is(err, sql.ErrConnDone) {
		return errorx.CodeInvalidDB
	}

	// 3. 常见 ORM 内置错误文案（按官方文案匹配，不依赖 ORM 包）
	if code := matchORMErrorText(err); code != 0 {
		return code
	}

	// 4. 兜底匹配驱动层抛出的原生文本特征
	if code := matchDriverErrorText(err); code != 0 {
		return code
	}

	// 5. 默认兜底数据库服务异常
	return errorx.CodeDBError
}

// textRule 描述一条“错误文案 → 业务码”的匹配规则。
// exact 为 true 时，仅当整串文案相等或文案以 ": 关键词" 结尾时命中，
// 用于 "registered"、"not implemented" 这类容易出现在非数据库错误中的泛化词。
type textRule struct {
	code     errorx.BizCode
	keywords []string
	exact    bool
}

// matchTextRules 按照规则顺序返回第一个命中的业务码，未命中返回 0。
func matchTextRules(msg string, rules []textRule) errorx.BizCode {
	for _, rule := range rules {
		for _, keyword := range rule.keywords {
			if rule.exact {
				if msg == keyword || strings.HasSuffix(msg, ": "+keyword) {
					return rule.code
				}
				continue
			}
			if strings.Contains(msg, keyword) {
				return rule.code
			}
		}
	}
	return 0
}

// matchORMErrorText 按常见 ORM 内置错误（sentinel）的官方文案做文本匹配。
//
// 采用文本匹配而非直接 import ORM 包，是为了让 db 包不把 ORM 及其依赖编译进
// 二进制。匹配方式：
//   - 先检查本层文案，再递归遍历错误链：优先走 Unwrap() []error（errors.Join），
//     否则走 errors.Unwrap 单链；任一层精确命中 sentinel 即返回；
//   - 只做整串精确匹配（允许历史写法 ": 关键词" 后缀），不做子串匹配，避免把
//     "config record not found in yaml" 这类非数据库错误误判为 404；
//   - 语义型错误（coder 接口、database/sql sentinel、驱动 SQLSTATE）优先于本函数。
//
// 注意：该匹配是“尽力而为”的文本兜底；对于被多层包装且改写了文案的错误，可能
// 退化为 CodeDBError，此时可通过 BizCoder/ErrorCoder 接口或 Wrap 显式指定错误码。
func matchORMErrorText(err error) errorx.BizCode {
	return matchErrorText(err, 0, matchORMMessage)
}

// matchORMMessage 对单层错误文案做精确匹配。
func matchORMMessage(msg string) errorx.BizCode {
	return matchTextRules(msg, ormTextRules)
}

// matchErrorText 对错误链逐层做文本匹配。
//
// errors.Join 返回的错误实现 Unwrap() []error，普通包装错误实现 Unwrap() error；
// 两种形态都要覆盖，否则 Join(errors.New("record not found"), ...) 这类纯文本
// 错误无法被 ORM/驱动规则识别。
func matchErrorText(err error, depth int, match func(string) errorx.BizCode) errorx.BizCode {
	if err == nil || isNilInterface(err) || depth >= errorxMaxErrorChainDepth {
		return 0
	}
	if code := match(strings.ToLower(err.Error())); code != 0 {
		return code
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range multi.Unwrap() {
			if code := matchErrorText(child, depth+1, match); code != 0 {
				return code
			}
		}
		return 0
	}
	return matchErrorText(errors.Unwrap(err), depth+1, match)
}

// errorxMaxErrorChainDepth 与 errorx 内部的错误链遍历上限保持一致，避免在
// 异常 Unwrap 实现上无限递归。
const errorxMaxErrorChainDepth = 64

// ormTextRules 是常见 ORM 内置文案到业务码的映射。
//
// 顺序敏感：越具体的特征越靠前（例如 "unsupported data type" 先于 "unsupported data"）。
// 所有规则都要求整串精确命中（或 ": 关键词" 后缀），避免泛化词误伤非数据库错误。
var ormTextRules = []textRule{
	{code: errorx.CodeResourceNotFound, keywords: []string{"record not found"}, exact: true},
	{code: errorx.CodeDuplicatedKey, keywords: []string{"duplicated key not allowed"}, exact: true},
	{code: errorx.CodeForeignKeyViolated, keywords: []string{"violates foreign key constraint"}, exact: true},
	{code: errorx.CodeCheckConstraintViolated, keywords: []string{"violates check constraint"}, exact: true},
	{code: errorx.CodeMissingWhereClause, keywords: []string{"where conditions required"}, exact: true},
	{code: errorx.CodePrimaryKeyRequired, keywords: []string{"primary key required"}, exact: true},
	{code: errorx.CodeModelValueRequired, keywords: []string{"model value required"}, exact: true},
	{code: errorx.CodeModelAccessibleFieldsRequired, keywords: []string{"model accessible fields required"}, exact: true},
	{code: errorx.CodeSubQueryRequired, keywords: []string{"sub query required"}, exact: true},
	{code: errorx.CodeUnsupportedDriver, keywords: []string{"unsupported driver"}, exact: true},
	{code: errorx.CodeInvalidData, keywords: []string{"unsupported data type", "unsupported data"}, exact: true},
	{code: errorx.CodeInvalidField, keywords: []string{"invalid field"}, exact: true},
	{code: errorx.CodeEmptySlice, keywords: []string{"empty slice found"}, exact: true},
	{code: errorx.CodeInvalidValueOfLength, keywords: []string{"invalid association values, length doesn't match"}, exact: true},
	{code: errorx.CodeInvalidValue, keywords: []string{"invalid value, should be pointer to struct or slice"}, exact: true},
	{code: errorx.CodePreloadNotAllowed, keywords: []string{"preload is not allowed when count is used"}, exact: true},
	{code: errorx.CodeInvalidTransaction, keywords: []string{"invalid transaction"}, exact: true},
	{code: errorx.CodeNotImplemented, keywords: []string{"not implemented"}, exact: true},
	{code: errorx.CodeUnsupportedRelation, keywords: []string{"unsupported relations"}, exact: true},
	{code: errorx.CodeRegistered, keywords: []string{"registered"}, exact: true},
	{code: errorx.CodeDryRunModeUnsupported, keywords: []string{"dry run mode unsupported"}, exact: true},
	{code: errorx.CodeInvalidDB, keywords: []string{"invalid db"}, exact: true},
}

// matchDriverErrorText acts as the defensive fallback in the Biz layer to match raw database
// driver error keywords (e.g., MySQL error codes, PostgreSQL SQLSTATEs, and SQLite constraint messages)
// that were not normalized by the Data layer's MapError.
//
// Dual-Defense Architecture & Maintenance Convention:
//   - Primary Line of Defense: the Data layer's own error mapper (if the caller has one).
//   - Secondary Fallback:      db.matchDriverErrorText (Biz layer).
//
// MAINTENANCE NOTE:
// Keep the error text patterns synchronized with the corresponding Data layer mapper.
// Whenever a new dialect (e.g., Oracle, ClickHouse, Dameng) or error pattern is introduced, update both places.
//
// 这里的规则只保留数据库驱动特有的强特征（错误号、SQLSTATE、SQLite 约束短语），
// 不使用 "record not found"、"duplicate entry"、"unique constraint" 等泛化词，
// 避免把缓存/配置/文件等非数据库错误误判为数据库约束错误。
//
// 匹配同样递归遍历错误链（含 errors.Join），但驱动错误通常直接出现在最外层，
// 递归主要是为了兼容 fmt.Errorf("...: %w", driverErr) 这类业务包装。
func matchDriverErrorText(err error) errorx.BizCode {
	return matchErrorText(err, 0, matchDriverMessage)
}

// matchDriverMessage 对单层错误文案做驱动特征匹配。
func matchDriverMessage(msg string) errorx.BizCode {
	if isBareCheckConstraintViolation(msg) {
		return errorx.CodeCheckConstraintViolated
	}
	return matchTextRules(msg, driverTextRules)
}

// isBareCheckConstraintViolation 识别不带错误号/SQLSTATE 的检查约束冲突文案：
//   - MySQL 8: "check constraint 'age_check' is violated."
//   - PostgreSQL 旧版: `check constraint "t_chk" of relation "t" is violated`
//
// 这两类文案既不含 "error 3819"/"violates check constraint"，也不含 SQLSTATE，
// 只靠 driverTextRules 会退化为 CodeDBError。匹配要求以 "check constraint" 开头
// 且包含 "is violated"，避免把 DDL 的 "failed to add check constraint" 误判为冲突。
func isBareCheckConstraintViolation(msg string) bool {
	return strings.HasPrefix(msg, "check constraint") && strings.Contains(msg, "is violated")
}

// driverTextRules 是数据库驱动原生错误到业务码的映射（按顺序匹配）。
var driverTextRules = []textRule{
	{code: errorx.CodeResourceNotFound, keywords: []string{"no rows in result set"}},
	{code: errorx.CodeDuplicatedKey, keywords: []string{
		"error 1062",
		"sqlstate 23505",
		"unique constraint failed",
		"duplicate key value violates unique constraint",
	}},
	{code: errorx.CodeForeignKeyViolated, keywords: []string{
		"foreign key constraint fails",
		"violates foreign key constraint",
		"cannot delete or update a parent row",
		"cannot add or update a child row",
		"constraint failed: foreign key",
		"error 1451",
		"error 1452",
		"sqlstate 23503",
	}},
	{code: errorx.CodeCheckConstraintViolated, keywords: []string{
		"check constraint failed",
		"violates check constraint",
		"constraint failed: check",
		"error 3819",
		"sqlstate 23514",
	}},
}
