package errorx

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
)

// BizCoder 允许底层错误自主声明对应的 BizCode。
// 任何实现了 BizCode() BizCode 的错误均可在 FromDBError 中直接映射为对应的业务错误码。
type BizCoder interface {
	BizCode() BizCode
}

// ErrorCoder 允许任意底层技术层/基础设施错误在不依赖 errorx 包的前提下，
// 通过返回整型错误码完成解耦映射。
type ErrorCoder interface {
	ErrorCode() int
}

// DBErrorMapper 是自定义的数据库错误映射函数，可通过 Options.DBErrorMappers 注入。
//
// 返回 (code, true) 表示命中并映射为该业务错误码；code 为 0 或 ok=false 时继续
// 尝试后续 mapper 与内置规则。mapper 在 BizCoder/ErrorCoder 与内置的
// database/sql、GORM 文案、驱动特征规则之前执行，可用于适配新方言/新驱动版本。
// 该钩子只作用于 Registry.FromDBError 与 Registry.IsDBErrorCode；包级的
// IsRecordNotFound 等判断函数不读取 Registry，仍只使用内置规则。
//
// mapper 可能被并发请求同时调用，必须并发安全且无状态；mapper 内 panic 会向上传播
// （不会被吞掉），如需容错请在 mapper 内部自行处理。
type DBErrorMapper func(err error) (BizCode, bool)

// FromDBError 将底层持久化层（GORM / database/sql / 驱动 / 自定义仓储等）返回的原始错误映射为具备明确语义的业务 *Error。
//
// 映射规则：
//   - 若 err 为 nil 或 typed-nil（如 (*MyError)(nil)），直接返回 nil；
//   - 若错误链中已存在 *Error，返回链中第一个（最外层）*Error；非 errorx 包装层
//     的文本不会保留（若提供了非空 msg[0]，则更新并返回克隆后的 *Error，同时清空
//     旧 PublicMsg()，避免覆盖后的内部文案继续作为公开文案返回）；
//   - 若 *Error 的 Code() 返回 CodeOK，按误用处理，归一为 CodeSystemError（500）并补栈；
//   - 若 Options.DBErrorMappers 中的 mapper 返回 (非零码, true)，立即采用该码；
//     所有 mapper 都未命中时才继续后续内置规则；
//   - 若 err 实现了 BizCoder 或 ErrorCoder 接口，优先映射为其声明的业务错误码；
//   - 若 err 为 context.Canceled 或 context.DeadlineExceeded，分别映射为 CodeCanceled 和 CodeDeadlineExceeded；
//   - 若 err 匹配已知的 database/sql 错误、GORM 内置错误文案或数据库约束错误，
//     映射为相应的业务错误码（如 CodeResourceNotFound, CodeDuplicatedKey 等）；
//   - 其他未识别的数据库底层错误，统一映射为 CodeDBError (数据服务异常)；
//   - 原始 err 会挂载为 cause；FromDBError 新建的错误（服务端 2xxxx / 外部依赖 3xxxx）
//     会额外附带调用栈，栈顶帧指向 FromDBError 的调用方；
//   - 错误链中已存在的 *Error 保留其原有栈（没有栈时也不会补栈），避免改变调用方
//     错误实例的身份与更早的现场；CodeOK 归一为 CodeSystemError 的分支例外，
//     会按需补栈。
//
// msg 为可选的覆盖文案：仅使用第一个参数 msg[0]；为空串或未传入时使用映射错误码的
// 默认文案，多余参数会被忽略。
func (r *Registry) FromDBError(err error, msg ...string) *Error {
	// typed-nil（接口非 nil、底层指针为 nil）按无错误处理：否则会被映射成
	// CodeDBError，并携带一个 Unwrap() 非 nil 的空错误作为 cause。
	if err == nil || isNilInterface(err) {
		return nil
	}

	// 1. 若已经是 *Error，保留或覆盖文案
	if e, ok := FromError(err); ok {
		d := e.core()
		if d.code == CodeOK {
			// CodeOK 不是错误：归一为服务端错误，避免 FromDBError 返回成功码。
			e = Clone(e)
			nd := e.mutable()
			nd.code = CodeSystemError
			nd.msg = r.Message(CodeSystemError)
			nd.status = r.HTTPStatus(CodeSystemError)
			nd.publicMsg = ""
			if len(nd.stack) == 0 && r.shouldCaptureStack(nd.code) {
				nd.stack = captureStack(1)
			}
		}
		if len(msg) > 0 && msg[0] != "" {
			cloned := Clone(e)
			nd := cloned.mutable()
			nd.msg = msg[0]
			// 覆盖文案后旧的 PublicMsg 已不再匹配，必须清空让响应层重新计算。
			nd.publicMsg = ""
			return cloned
		}
		return e
	}

	// 2. 匹配具体错误码（Registry 自定义 mapper 优先）
	code := r.mapDBErrorToCode(err)

	// 3. 构建 *Error（wrap 内部按错误码决定是否抓栈，栈顶帧指向本函数的调用方）
	var customMsg string
	if len(msg) > 0 {
		customMsg = msg[0]
	}
	return r.wrap(err, code, customMsg)
}

// IsRecordNotFound 检查错误是否代表“记录未找到”错误 (CodeResourceNotFound)。
// 支持判断 *Error、实现了 BizCoder/ErrorCoder 的自定义错误、GORM 内置错误文案、sql.ErrNoRows 以及原生驱动文本特征。
// 该函数不读取 Registry；需要感知 Options.DBErrorMappers 时请使用
// (*Registry).IsDBErrorCode。
func IsRecordNotFound(err error) bool {
	return matchesDBErrorCode(err, CodeResourceNotFound)
}

// IsDuplicatedKey 检查错误是否代表“唯一性约束冲突”错误 (CodeDuplicatedKey)。
// 支持判断 *Error、实现了 BizCoder/ErrorCoder 的自定义错误、GORM 内置错误文案以及原生驱动文本特征。
// 该函数不读取 Registry；需要感知 Options.DBErrorMappers 时请使用
// (*Registry).IsDBErrorCode。
func IsDuplicatedKey(err error) bool {
	return matchesDBErrorCode(err, CodeDuplicatedKey)
}

// IsForeignKeyViolated 检查错误是否代表“外键约束冲突”错误 (CodeForeignKeyViolated)。
// 支持判断 *Error、实现了 BizCoder/ErrorCoder 的自定义错误、GORM 内置错误文案以及原生驱动文本特征。
// 该函数不读取 Registry；需要感知 Options.DBErrorMappers 时请使用
// (*Registry).IsDBErrorCode。
func IsForeignKeyViolated(err error) bool {
	return matchesDBErrorCode(err, CodeForeignKeyViolated)
}

// IsCheckConstraintViolated 检查错误是否代表“检查约束冲突”错误 (CodeCheckConstraintViolated)。
// 支持判断 *Error、实现了 BizCoder/ErrorCoder 的自定义错误、GORM 内置错误文案以及原生驱动文本特征。
// 该函数不读取 Registry；需要感知 Options.DBErrorMappers 时请使用
// (*Registry).IsDBErrorCode。
func IsCheckConstraintViolated(err error) bool {
	return matchesDBErrorCode(err, CodeCheckConstraintViolated)
}

// IsDBErrorCode 是 Registry 作用域的数据库错误判断：与包级 IsRecordNotFound 等
// 辅助函数不同，它先执行该 Registry 的 Options.DBErrorMappers，再回退到内置映射
// 规则，因此能识别自定义 mapper 接管的方言错误。code 可为任意业务错误码。
// 注意：若 err 已包含 *Error，则只比较最外层 Code()，不会执行 DBErrorMappers；
// 需要 mapper 语义时请传入原始数据库错误。
func (r *Registry) IsDBErrorCode(err error, code BizCode) bool {
	if e, ok := FromError(err); ok {
		// FromDBError 对已有的 *Error 原样返回，不会被 mapper 改写错误码；
		// 这里保持同样的语义，避免 mapper 宣称一个与实例不符的码。
		return e.Code() == code
	}
	return matchesDBErrorCodeWith(r.mapDBErrorToCode, err, code)
}

// matchesDBErrorCode 判断 err 是否应映射为指定业务错误码。
// 依次检查：已有 *Error 的错误码、自定义 BizCoder/ErrorCoder、完整的 DB 错误映射。
func matchesDBErrorCode(err error, code BizCode) bool {
	return matchesDBErrorCodeWith(mapDBErrorToCode, err, code)
}

// matchesDBErrorCodeWith 使用给定映射函数执行数据库错误判断，供包级辅助函数
// 与 Registry 作用域判断复用。
func matchesDBErrorCodeWith(mapper func(error) BizCode, err error, code BizCode) bool {
	if err == nil {
		return false
	}
	// 已包含 *Error 时只比较它的 Code()，与 Registry.IsDBErrorCode 和
	// FromDBError（不覆盖已有 *Error 的码）保持一致。否则
	// Wrap(errors.New("record not found"), CodeDBError) 会被文本兜底误判为 404。
	if e, ok := FromError(err); ok {
		return e.Code() == code
	}
	if IsCode(err, code) {
		return true
	}
	if matchCustomErrorCode(err) == code {
		return true
	}
	return mapper(err) == code
}

// matchCustomErrorCode 尝试从实现了 BizCoder 或 ErrorCoder 接口的底层错误中提取错误码。
func matchCustomErrorCode(err error) BizCode {
	var bc BizCoder
	if errors.As(err, &bc) && !isNilInterface(bc) {
		if code := bc.BizCode(); code != 0 {
			return code
		}
	}
	var ec ErrorCoder
	if errors.As(err, &ec) && !isNilInterface(ec) {
		if code := BizCode(ec.ErrorCode()); code != 0 {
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
func (r *Registry) mapDBErrorToCode(err error) BizCode {
	for _, mapper := range r.dbErrorMappers {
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
func mapDBErrorToCode(err error) BizCode {
	// 0. 优先识别实现了 BizCoder 或 ErrorCoder 的自定义数据层错误（解耦 Data 层错误体系）
	if code := matchCustomErrorCode(err); code != 0 {
		return code
	}

	// 1. 上下文异常优先识别
	if errors.Is(err, context.Canceled) {
		return CodeCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeDeadlineExceeded
	}

	// 2. database/sql 标准错误
	if errors.Is(err, sql.ErrNoRows) {
		return CodeResourceNotFound
	}
	if errors.Is(err, sql.ErrTxDone) {
		return CodeInvalidTransaction
	}
	if errors.Is(err, sql.ErrConnDone) {
		return CodeInvalidDB
	}

	// 3. GORM 内置错误（按官方文案匹配，兼容 gorm.ErrRecordNotFound 等 sentinel）
	//    errorx 运行时与 GORM 解耦，真实 GORM 文案契约由 internal/gormcontract 独立模块的测试钉住。
	if code := matchGormErrorText(err); code != 0 {
		return code
	}

	// 4. 兜底匹配驱动层抛出的原生文本特征
	if code := matchDriverErrorText(err); code != 0 {
		return code
	}

	// 5. 默认兜底数据库服务异常
	return CodeDBError
}

// textRule 描述一条“错误文案 → 业务码”的匹配规则。
// exact 为 true 时，仅当整串文案相等或文案以 ": 关键词" 结尾时命中，
// 用于 "registered"、"not implemented" 这类容易出现在非数据库错误中的泛化词。
type textRule struct {
	code     BizCode
	keywords []string
	exact    bool
}

// matchTextRules 按照规则顺序返回第一个命中的业务码，未命中返回 0。
func matchTextRules(msg string, rules []textRule) BizCode {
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

// matchGormErrorText 按 GORM 内置错误（sentinel）的官方文案做文本匹配。
//
// 采用文本匹配而非直接 import gorm.io/gorm，是为了让只使用错误码/日志/HTTP 能力、
// 不使用 GORM 的调用方不必把 GORM 及其依赖编译进二进制。errorx 模块本身不依赖
// gorm；真实 GORM 错误对象的兼容性由 internal/gormcontract 独立模块的契约测试钉住，
// GORM 升级若改动文案，测试会立即失败提醒同步。
//
// 匹配方式：
//   - 先检查本层文案，再递归遍历错误链：优先走 Unwrap() []error（errors.Join），
//     否则走 errors.Unwrap 单链；任一层精确命中 GORM sentinel 即返回；
//   - 只做整串精确匹配（允许历史写法 ": 关键词" 后缀），不做子串匹配，避免把
//     "config record not found in yaml" 这类非数据库错误误判为 404；
//   - 语义型错误（coder 接口、database/sql sentinel、驱动 SQLSTATE）优先于本函数。
//
// 注意：该匹配是“尽力而为”的文本兜底；对于被多层包装且改写了文案的错误，可能
// 退化为 CodeDBError，此时可通过 BizCoder/ErrorCoder 接口或 Wrap 显式指定错误码。
func matchGormErrorText(err error) BizCode {
	return matchErrorText(err, 0, matchGormMessage)
}

// matchGormMessage 对单层错误文案做精确匹配。
func matchGormMessage(msg string) BizCode {
	return matchTextRules(msg, gormTextRules)
}

// matchErrorText 对错误链逐层做文本匹配。
//
// errors.Join 返回的错误实现 Unwrap() []error，普通包装错误实现 Unwrap() error；
// 两种形态都要覆盖，否则 Join(errors.New("record not found"), ...) 这类纯文本
// 错误无法被 GORM/驱动规则识别。
func matchErrorText(err error, depth int, match func(string) BizCode) BizCode {
	if err == nil || isNilInterface(err) || depth >= maxErrorChainDepth {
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

// gormTextRules 是 GORM 内置文案到业务码的映射。
//
// 顺序敏感：越具体的特征越靠前（例如 "unsupported data type" 先于 "unsupported data"）。
// 所有规则都要求整串精确命中（或 ": 关键词" 后缀），避免泛化词误伤非数据库错误。
var gormTextRules = []textRule{
	{code: CodeResourceNotFound, keywords: []string{"record not found"}, exact: true},
	{code: CodeDuplicatedKey, keywords: []string{"duplicated key not allowed"}, exact: true},
	{code: CodeForeignKeyViolated, keywords: []string{"violates foreign key constraint"}, exact: true},
	{code: CodeCheckConstraintViolated, keywords: []string{"violates check constraint"}, exact: true},
	{code: CodeMissingWhereClause, keywords: []string{"where conditions required"}, exact: true},
	{code: CodePrimaryKeyRequired, keywords: []string{"primary key required"}, exact: true},
	{code: CodeModelValueRequired, keywords: []string{"model value required"}, exact: true},
	{code: CodeModelAccessibleFieldsRequired, keywords: []string{"model accessible fields required"}, exact: true},
	{code: CodeSubQueryRequired, keywords: []string{"sub query required"}, exact: true},
	{code: CodeUnsupportedDriver, keywords: []string{"unsupported driver"}, exact: true},
	{code: CodeInvalidData, keywords: []string{"unsupported data type", "unsupported data"}, exact: true},
	{code: CodeInvalidField, keywords: []string{"invalid field"}, exact: true},
	{code: CodeEmptySlice, keywords: []string{"empty slice found"}, exact: true},
	{code: CodeInvalidValueOfLength, keywords: []string{"invalid association values, length doesn't match"}, exact: true},
	{code: CodeInvalidValue, keywords: []string{"invalid value, should be pointer to struct or slice"}, exact: true},
	{code: CodePreloadNotAllowed, keywords: []string{"preload is not allowed when count is used"}, exact: true},
	{code: CodeInvalidTransaction, keywords: []string{"invalid transaction"}, exact: true},
	{code: CodeNotImplemented, keywords: []string{"not implemented"}, exact: true},
	{code: CodeUnsupportedRelation, keywords: []string{"unsupported relations"}, exact: true},
	{code: CodeRegistered, keywords: []string{"registered"}, exact: true},
	{code: CodeDryRunModeUnsupported, keywords: []string{"dry run mode unsupported"}, exact: true},
	{code: CodeInvalidDB, keywords: []string{"invalid db"}, exact: true},
}

// matchDriverErrorText acts as the defensive fallback in the Biz layer to match raw database
// driver error keywords (e.g., MySQL error codes, PostgreSQL SQLSTATEs, and SQLite constraint messages)
// that were not normalized by GORM's ErrorTranslator or the Data layer's MapError.
//
// Dual-Defense Architecture & Maintenance Convention:
//   - Primary Line of Defense: the Data layer's own error mapper (if the caller has one).
//   - Secondary Fallback:      errorx.matchDriverErrorText (Biz layer).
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
func matchDriverErrorText(err error) BizCode {
	return matchErrorText(err, 0, matchDriverMessage)
}

// matchDriverMessage 对单层错误文案做驱动特征匹配。
func matchDriverMessage(msg string) BizCode {
	if isBareCheckConstraintViolation(msg) {
		return CodeCheckConstraintViolated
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
	{code: CodeResourceNotFound, keywords: []string{"no rows in result set"}},
	{code: CodeDuplicatedKey, keywords: []string{
		"error 1062",
		"sqlstate 23505",
		"unique constraint failed",
		"duplicate key value violates unique constraint",
	}},
	{code: CodeForeignKeyViolated, keywords: []string{
		"foreign key constraint fails",
		"violates foreign key constraint",
		"cannot delete or update a parent row",
		"cannot add or update a child row",
		"constraint failed: foreign key",
		"error 1451",
		"error 1452",
		"sqlstate 23503",
	}},
	{code: CodeCheckConstraintViolated, keywords: []string{
		"check constraint failed",
		"violates check constraint",
		"constraint failed: check",
		"error 3819",
		"sqlstate 23514",
	}},
}
