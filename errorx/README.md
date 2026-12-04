# errorx

`errorx` 是一个结构化业务错误处理包，提供错误码分段、错误包裹与堆栈记录、数据库错误映射、Web 统一响应与 panic 兜底能力。

运行时零重依赖：包本身不 `import` `net/http` 与 `gorm.io/gorm`（HTTP 状态码使用本地常量；GORM 仅存在于独立契约测试模块 [internal/gormcontract](./internal/gormcontract) 中），因此 CLI 等场景不会被迫把 Web 框架与 ORM 编译进二进制。

```go
import "github.com/keron-8620/go-pkg/errorx"

reg := errorx.NewRegistry(errorx.Options{}) // 应用启动时创建，按需注入 Options
// Registry 含锁与 atomic 状态，创建后请始终传递同一 *Registry，不要按值复制。
```

要求 Go 1.24 及以上（基准测试使用 `testing.B.Loop`；运行时只依赖标准库，不依赖 Web 框架或 ORM）。变更记录见 [CHANGELOG.md](CHANGELOG.md)。

## 特性

- **统一的错误码体系**：5 位数字编码，按首位区分客户端错误、服务端错误、外部依赖错误和业务规则错误。
- **错误码 ↔ HTTP 状态码映射**：内置映射、区间兜底，并支持按 Registry 实例注册/注销/重置自定义映射。
- **错误包裹**：`Wrap`/`Wrapf` 保留底层 cause，支持 `errors.Is`/`errors.As`/`errors.Join` 语义。
- **按需堆栈**：服务端错误与外部依赖错误自动记录调用栈，客户端错误零额外开销；栈顶帧指向业务调用方，不包含包内部帧。
- **可读输出**：`*Error` 的 `Error()`、`%v`、`%+v`、`%#v`、`%q` 以及 `slog.LogValuer` 友好；`Error` 值也实现安全的 `String()`，`%v` 不会反射泄漏内部字段，`%#v` 只显示内部指针。文本动词支持宽度/精度；**`*Error`** 的整数动词（`%d`/`%x` 等）直接输出业务错误码，便于日志按码检索（`Error` 值只实现 `String()`，整数动词仍按结构体打印）。
- **数据库错误映射**：识别 GORM 内置错误文案（如 `ErrRecordNotFound`）、`database/sql` 标准错误、唯一键/外键/检查约束冲突及常见驱动的原生错误文本。
- **Web 集成**：`(*Registry).RespondWithError` 输出统一响应体，支持公开/内部文案分离（`WithPublicMessage`），5xx 自动记录日志；`Recover`/`RecoverWithFilter` 将 panic 转换为 500 响应。

## 错误码分段

| 区间 | 含义 | 默认 HTTP |
| --- | --- | --- |
| `0` | 成功 | 200 |
| `1xxxx` | 客户端错误 | 400（部分精确映射，见下） |
| `2xxxx` | 服务端内部错误 | 500 |
| `3xxxx` | 外部依赖错误 | 502（缓存/消息队列为 503） |
| `4xxxx` | 业务规则错误 | 400（部分精确映射） |

常用错误码：

| 错误码 | 常量 | 说明 | HTTP |
| --- | --- | --- | --- |
| 10001 | `CodeInvalidParam` | 参数校验失败 | 400 |
| 10102 | `CodeCanceled` | 操作取消（客户端主动断开） | 499 |
| 10101 | `CodeNoContext` | 上下文为空（内部漏传） | 500 |
| 10103 | `CodeDeadlineExceeded` | 操作超时 | 504 |
| 10401 | `CodeUnauthorized` | 未登录或凭证无效 | 401 |
| 10403 | `CodeForbidden` | 无权限访问 | 403 |
| 10404 | `CodeResourceNotFound` | 资源不存在 | 404 |
| 10405 | `CodeMethodNotAllowed` | 请求方法不允许 | 405 |
| 10408 | `CodeRequestTimeout` | 请求超时 | 408 |
| 10409 | `CodeResourceAlreadyExists` | 资源已存在或冲突 | 409 |
| 10429 | `CodeTooManyRequests` | 请求过于频繁/限流 | 429 |
| 20000 | `CodeSystemError` | 系统繁忙 | 500 |
| 20001 | `CodeDBError` | 数据服务异常 | 500 |
| 20003 | `CodePanic` | 服务内部崩溃 | 500 |
| 30000 | `CodeExternalError` | 依赖服务异常 | 502 |
| 30002 | `CodeCacheError` | 缓存服务异常 | 503 |
| 30003 | `CodeMQError` | 消息队列异常 | 503 |
| 30005 | `CodeGatewayTimeout` | 网关上游超时 | 504 |
| 40001 | `CodePreconditionFailed` | 业务前置条件不满足 | 412 |
| 40002 | `CodeOperationNotAllowed` | 当前状态不允许此操作 | 409 |
| 40003 | `CodeOptimisticLockFailed` | 数据已被修改/版本冲突 | 409 |
| 41002 | `CodeDuplicatedKey` | 唯一性约束冲突 | 409 |
| 41003 | `CodeForeignKeyViolated` | 外键约束冲突 | 409 |
| 41004 | `CodeCheckConstraintViolated` | 检查约束冲突 | 409 |

- `CodeRateLimitExceeded`（= `CodeTooManyRequests`）与 `CodeRecordNotFound`（= `CodeResourceNotFound`）为兼容保留的 **Deprecated 别名**，新代码请使用规范名。注意这两个别名的数值已统一到规范码（`10429` / `10404`，旧值分别为 `10430` / `41001`）；错误码值属于对外协议，升级前请确认消费方。
- GORM 使用方式错误（如缺少 where 条件、主键未设置、无效字段等，`21009`–`21018`）属于服务端编程错误，按 `2xxxx`（500 + 抓栈）处理，不应伪装成 `4xxxx` 客户端错误。
- 原先占用 `41005`–`41014` 的这 10 个错误码已迁移到 `21009`–`21018`；若已依赖旧数值，请同步更新。
- 完整的错误码清单见 [code.go](code.go) 与 [message.go](message.go)。

## 快速开始

```go
// 创建 Registry（可注入文案、状态映射、DB mapper、logger、autoLog 与抓栈策略）
reg := errorx.NewRegistry(errorx.Options{})

// 构造错误
err := reg.New(errorx.CodeInvalidParam, "用户名不能为空")
err = reg.New(errorx.CodeResourceNotFound, "")          // 使用默认文案
err = reg.Errorf(errorx.CodeInvalidParam, "字段 %s 非法", "age")

// 包裹底层错误
err = reg.Wrap(sqlErr, errorx.CodeDBError, "查询用户失败")
err = reg.Wrapf(sqlErr, errorx.CodeDBError, "查询用户 %s 失败", id)

// 附加结构化信息
err = err.WithField("biz_id", "u-1").
	WithMetadata(map[string]any{"trace_id": "abc"}).
	WithDetails("email invalid").
	WithPublicMessage("请求参数不合法") // 回给客户端的文案；Msg 保留内部细节

// 判断与提取
if errorx.IsCode(err, errorx.CodeDBError) { ... }
bizErr, ok := errorx.FromError(err)   // 错误链中最外层的 *Error
codes := errorx.Codes(err)            // 错误链中全部业务错误码（按序去重）
```

- `IsCode`/`Codes` 沿 `Unwrap`/`errors.Join` 遍历错误链，最多 64 层：循环或异常深的错误链会被截断（`IsCode` 按未命中处理，`Codes` 返回已收集部分），不会挂死；正常业务错误链远低于该上限。
- `FromError` 只返回错误链中最外层的 `*Error`，`Codes` 会枚举链上全部业务错误码（按出现顺序去重）。
- `WithDetails` 会在传入时深拷贝明细；`Details()` 返回的也是深拷贝。覆盖 map/slice/指针/数组与结构体的导出字段；结构体的未导出字段是有意例外（保持浅拷贝），避免破坏 `time.Time` 等标准库类型。克隆切片的容量会收缩为 `len`（避免把 `len` 之外的隐藏尾部一并零填充、也避免按原 `cap` 放大内存），需要保留容量的类型请实现 `DeepCopier`。实现了 `DeepCopier`（`DeepCopy() any`）的值由自身决定复制方式；`error` 值按原样保留，以维持 `errors.Is`/`errors.As` 身份。非敏感错误（4xx 业务/客户端错误）的明细会原样返回客户端；2xxxx/3xxxx、未知码与自定义 5xx 一律不返回。明细会原样进入 JSON 响应，因此必须是可 JSON 序列化的数据（不要放入 func/chan 或仅含未导出字段的类型）。`*Error` 的 `%+v`/slog 仍会展示明细用于日志，请勿放入敏感数据。`slog.LogValue` 每次调用也会复制非空 `details`/`metadata` 以隔离 handler；高频日志路径上应避免放入过大的明细。若未导出字段承载可变或敏感数据，请实现 `DeepCopier` 或避免放入明细。

### 错误码方法

```go
code := errorx.CodeInvalidParam
code.Int()                 // 10001
code.String()              // "10001"
code.IsClientError()       // true
code.IsServerError()       // false
code.IsDependencyError()   // false
code.IsBusinessError()     // false

reg.Message(code)          // 默认文案或 Registry 自定义文案
reg.HTTPStatus(code)       // 400（含 Registry 自定义映射）
reg.New(code, "")          // *Error
reg.Errorf(code, "...")    // *Error
```

## 堆栈策略

| 错误码区间 | 自动记录堆栈 | 说明 |
| --- | --- | --- |
| `2xxxx` 服务端错误 | ✅ | 需要定位内部异常 |
| `3xxxx` 外部依赖错误 | ✅ | 需要定位依赖调用点 |
| `1xxxx` 客户端错误 | ❌ | 高频路径，避免性能开销 |
| `4xxxx` 业务规则错误 | ❌ | 业务分支，通常无需堆栈 |
| 其他映射为 `5xx` 的未知码 | ✅ | 例如自定义 `59999`，按服务端错误处理 |

- 栈顶帧为**业务调用方**（`Registry.Wrap`、`Registry.FromDBError` 等包内方法不会出现在栈中）。
- 堆栈保存在 `*Error` 自身（仅存 PC 列表，`Stack()` 时才解析为文本）；`Wrap`/`Wrapf`/`WithCause`/`FromDBError` 仅在目标错误码需要堆栈且当前没有栈时记录调用栈，避免覆盖更早的现场。
- `FromDBError` 遇到错误链中已有的 `*Error` 时保留其原始堆栈，不会补栈；只有新建错误才按错误码抓栈。`CodeOK` 归一为 `CodeSystemError` 的误用分支例外，会按需补栈。
- `1xxxx` 中默认抓栈的例外有两个：`CodeDeadlineExceeded`（`10103`）通常来自服务端处理或下游超时；`CodeNoContext`（`10101`）语义是内部漏传 context，按 500 处理。两者都需要定位调用点。
- 未落入 `1xxxx`–`4xxxx` 的未知错误码按 `HTTPStatus()` 兜底：映射为 `5xx` 时同样自动抓栈（如 `BizCode(59999)`），避免“状态 500 却没有调用栈”。
- cause 原样保留，不修改底层错误，`errors.Is`/`errors.As` 可正常穿透。
- 可显式记录：`reg.NewWithStack`、`reg.ErrorfWithStack`、`(*Error).WithStack`。
- 全局关闭自动抓栈：`errorx.NewRegistry(errorx.Options{DisableStackCapture: true})`。关闭后服务端错误、依赖错误、未知 5xx、`FromDBError` 新建错误以及 `WithCause` 的补栈都不再抓栈；`NewWithStack`/`ErrorfWithStack`/`WithStack` 仍然强制抓栈，适合高频服务端错误路径或已在入口统一采集堆栈的场景。
- 查看内置堆栈：`err.Stack()`（纯栈帧文本），或 `fmt.Sprintf("%+v", err)`。
- 对 `*Error` 取错误码做日志字段：`fmt.Sprintf("%d", bizErr)` 等价于 `int(bizErr.Code())`；`Error` 值没有整数动词，会按结构体打印。

## Web 集成

响应上下文只需实现一个方法，因此不绑定具体框架：

```go
type ResponseContext interface {
	AbortWithStatusJSON(code int, jsonObj any)
}
```

```go
func handler(c framework.Context) {
	if err := doSomething(); err != nil {
		reg.RespondWithError(c, err)
	}
}

// 中间件兜底 panic
func middleware(c framework.Context) {
	defer reg.Recover(c)
	c.Next()
}

// net/http 的 ErrAbortHandler 无论 filter 如何都会原样上抛；
// filter 只作用于其它 panic（例如业务自定义 sentinel）：
defer reg.RecoverWithFilter(c, func(v any) bool {
	return v != errClientGone
})
```

统一响应体：

```json
{"code": 10404, "msg": "请求的资源不存在", "data": null}
{"code": 10006, "msg": "参数验证错误", "data": ["email invalid", "age must be positive"]}
```

- `ResponseContext.AbortWithStatusJSON` 的 `jsonObj` 是公开结构体 `errorx.ErrorResponse`（字段 `code`/`msg`/`data`），可直接交给框架序列化（Gin 等可直接传入），也可按该类型断言读取字段；不要断言为 `map[string]any`。`jsonObj` 的 `data` 字段对非敏感错误携带 `Details()`，其余情况为 `null`。
- 非 `*Error` 的错误统一按 `CodeSystemError`（500）返回；不会在包内抓取只会指向 `http.go` 的调用栈，原始错误仍作为 cause 记录。`context.Canceled` 与 `context.DeadlineExceeded` 例外：分别映射为 `CodeCanceled`（499）和 `CodeDeadlineExceeded`（504），避免把客户端取消或超时误报成系统繁忙。
- 响应体 `msg` 的取值顺序：`PublicMsg()` > 敏感错误固定安全文案（`系统繁忙，请稍后重试`）> 非敏感错误的 `Msg()`。敏感错误包括 2xxxx、3xxxx、未知码、以及最终映射为 5xx 的错误；即使把 `CodeDBError` 自定义映射成 400，也不会把 SQL/下游地址/ORM 细节写回客户端。敏感错误的响应 `data` 恒为 `null`；但 `Details()`/`Metadata()` 访问器不做敏感判断，仍返回内部明细，完整信息应仅用于日志/排障，请勿在其中放入敏感数据。
- 直接 `json.Marshal(err)` 或 `c.JSON(status, err)` 也会走 `Error.MarshalJSON`，与 `RespondWithError` 使用同一套脱敏规则（`msg` 采用公开文案，且不输出 `metadata`、`cause` 与调用栈）；推荐仍然使用 `RespondWithError`，避免自己计算 HTTP 状态码。敏感错误即使被自定义为 4xx，`msg`/`data` 仍会被抑制；非敏感错误的明细会原样返回给客户端，请勿放入敏感数据。`MarshalJSON` 定义在值接收者上，`*Error` 与 `Error` 值都会脱敏；`json.Marshal((*Error)(nil))` 输出 `null`，但直接调用 nil 指针的 `.MarshalJSON()` 会 panic。
- 误用 `CodeOK` 调用 `RespondWithError` 或直接 `json.Marshal(err)` 时按 `CodeSystemError`（500）处理，不会返回 200/code=0（`MarshalJSON` 为保证序列化无副作用，不额外记录日志）。
- `(*Error).UnmarshalJSON` 在 nil 接收者上返回明确错误（不 panic，也不再静默成功）；只恢复正数码值：`{"code":0}`、负数或缺失 `code` 会返回错误且不改动接收者；`msg`/`data` 不会从响应体恢复，读取完整响应请使用独立 DTO。解码得到的错误只含 `code`，`HTTPStatus()` 会按内置映射重新计算（自定义映射与显式状态不会随响应体传输），因此不要直接交给 `RespondWithError` 写回，除非确实希望按内置映射重新渲染；解码错误带内部标记，上述误用会记录一条 Warn 提示（状态按内置映射重算）。
- `Error` 值的 `String()` 对敏感错误只输出错误码，`(*Error).Error()` 仍包含 msg/cause（面向日志）；把错误交给 `fmt`/slog 时请按用途选择值或指针。
- `c == nil` 时不静默丢弃错误，会通过当前 logger 记录一条 Error 日志。
- 5xx 响应会自动通过当前 logger 记录一条错误日志（含 code、msg、cause；`*Error` 有调用栈时含 stack；非 `*Error` 的原始错误不会额外抓取包内栈）；可通过 `reg.SetAutoLog(false)` 关闭。可用 `reg.SetLogger(logger)` 注入自定义 `*slog.Logger`，传入 `nil` 恢复 `slog.Default()`。
- `reg.Recover(c)` 捕获 panic 后返回 `CodePanic`（20003/500），panic 信息与 `debug.Stack()` 存入错误元数据（不返回给客户端）；panic 现场会**始终**通过当前 logger 记录一次，不受 `SetAutoLog(false)` 影响（且不会重复记录 5xx 响应日志）。`RecoverWithFilter` 的 filter 返回 false 时保持原 panic 继续向上传播；`net/http.ErrAbortHandler` 是“中止响应”控制信号，不受 filter 影响、始终原样上抛（过滤掉它会把已中止的连接再写成 500）。`Recover` 同样通过错误文本识别该信号并上抛，因此包本身仍不 `import` `net/http`；识别依赖标准库文案，升级 Go 版本时契约测试 `TestErrAbortHandlerText_Contract` 会失败提醒同步（更换标准库实现时需同步 `errAbortHandlerText`）。

### 状态码映射

映射优先级：**自定义注册 > 精确匹配 > 区间兜底**。注册时只接受 `400`–`599` 的状态码：错误响应不允许 2xx/3xx（会让客户端误判成功或触发重定向），204/205/304 也不携带响应体；非法值会被忽略并记录 Warn。未登记的未知错误码按区间兜底，`5xxxx` 归为 500 而不是 200。

| 错误码 | HTTP 状态码 |
| --- | --- |
| 认证类（`CodeUnauthorized` 等） | 401 |
| 权限类（`CodeForbidden`、`CodeAccountLocked`） | 403 |
| `CodeResourceNotFound` | 404 |
| `CodeMethodNotAllowed` | 405 |
| 冲突类（已存在/唯一键/外键/乐观锁/数据完整性/检查约束/状态不允许） | 409 |
| `CodePreconditionFailed` | 412 |
| `CodeRequestBodyTooLarge` | 413 |
| `CodeUnsupportedMediaType` | 415 |
| `CodeTooManyRequests` | 429 |
| `CodeRequestTimeout` | 408 |
| `CodeCanceled` | 499（nginx 扩展状态码 Client Closed Request） |
| `CodeTimeout`/`CodeGatewayTimeout`/`CodeDeadlineExceeded` | 504 |
| `CodeCacheError`/`CodeMQError` | 503 |
| `CodeExternalError`/`CodeThirdPartyError`/`CodeRPCError` | 502 |
| `CodeNotImplemented` | 501 |

运行时自定义：

```go
reg.RegisterHTTPStatus(errorx.BizCode(49999), http.StatusTeapot)
reg.RegisterHTTPStatuses(map[errorx.BizCode]int{errorx.CodeInvalidParam: http.StatusUnprocessableEntity})
reg.UnregisterHTTPStatus(errorx.BizCode(49999))
reg.ResetHTTPStatuses() // 恢复内置映射
```

## 数据库错误映射

```go
err := reg.FromDBError(dbErr)          // 使用规范码默认文案
err = reg.FromDBError(dbErr, "用户不存在") // 覆盖文案

if errorx.IsRecordNotFound(err) { ... }
if errorx.IsDuplicatedKey(err) { ... }
if errorx.IsForeignKeyViolated(err) { ... }
if errorx.IsCheckConstraintViolated(err) { ... }

// 需要感知本 Registry 的 Options.DBErrorMappers 时，传原始 DB 错误：
if reg.IsDBErrorCode(dbErr, errorx.CodeDuplicatedKey) { ... }
```

`FromDBError` 的行为：

1. `err == nil` 返回 `nil`。
2. 错误链中已有 `*Error` 时返回链中第一个（最外层）`*Error`；非 errorx 包装层的文本不会保留。传入非空 msg 时返回覆盖 `Msg()` 的副本（`Clone`），并清空旧 `PublicMsg()`，避免覆盖后的内部文案继续作为公开文案返回。已有 `*Error` 保留其原始堆栈（即使没有堆栈也不补栈）；若 `*Error` 的码为 `CodeOK`，按误用归一为 `CodeSystemError` 并补栈。
3. 依次执行 `Options.DBErrorMappers` 中的自定义 mapper；某个 mapper 返回 `(非零码, true)` 时立即采用，不再走后续内置规则。mapper 适合数据库驱动/方言的强特征识别（如 Oracle `ORA-00001`）。
4. 识别实现 `BizCode() BizCode` / `ErrorCode() int` 接口的自定义错误。
5. 识别 `database/sql` 标准错误：`sql.ErrNoRows`、`sql.ErrTxDone`、`sql.ErrConnDone`。
6. 递归遍历错误链（单链 `Unwrap() error` 与 `errors.Join` 的 `Unwrap() []error`），按 GORM 内置错误的官方文案**精确**映射错误码（如 `"record not found"`、`"duplicated key not allowed"`），不做子串匹配。包运行时不依赖 gorm；真实 GORM 错误对象的文案契约由独立模块 [internal/gormcontract](./internal/gormcontract) 的测试钉住，GORM 升级导致文案变化时测试会失败提醒同步。
7. 按常见驱动的原生错误文本识别唯一键、外键、检查约束冲突（MySQL/PostgreSQL/SQLite）；其他方言（Oracle、SQL Server 等）请通过 `Options.DBErrorMappers` 接入。
8. 无法识别时兜底为 `CodeDBError`（数据服务异常）。

```go
reg := errorx.NewRegistry(errorx.Options{
	DBErrorMappers: []errorx.DBErrorMapper{
		func(err error) (errorx.BizCode, bool) {
			if isOracleUniqueViolation(err) { // 自定义方言强特征
				return errorx.CodeDuplicatedKey, true
			}
			return 0, false
		},
	},
})
```

> `DBErrorMappers` 只在 `FromDBError` 与 `(*Registry).IsDBErrorCode` 中生效；包级 `IsRecordNotFound`/`IsDuplicatedKey` 等辅助函数仍只使用内置规则。`IsDBErrorCode` 对已含 `*Error` 的错误只比较最外层 `Code()`，不会执行 mapper；需要 mapper 语义时请传原始 DB 错误。跨多个 Registry 复用时请保持 mapper 无状态（mapper 在构造 Registry 时被复制，之后修改切片不影响已创建的 Registry）。

> `msg` 为可选覆盖文案，仅使用第一个参数 `msg[0]`；为空串或未传入时使用映射错误码的默认文案，多余参数会被忽略。
>
> 第 2 点意味着：若 `*Error` 已被外层 `fmt.Errorf("repo layer: %w", err)` 包装，外层上下文文本不会保留；需要保留请自行 `Wrap` 或通过 msg 参数覆盖。
>
> 文本匹配是 Data 层一级防护之外的二级兜底；若 Data 层有独立的错误映射实现，新增数据库方言或错误特征时请保持两处规则同步。
>
> 为避免误伤普通业务错误：GORM 文案只做逐层精确匹配；驱动规则只保留错误号、SQLSTATE、`unique constraint failed` 等强特征，不再匹配泛化的 `record not found`、`duplicate entry`、`unique constraint`。`config record not found in yaml`、`duplicate entry in cache`、`invalid field name in config` 等文本会兜底为 `CodeDBError`。`errors.Join` 产生的多条错误也会逐条检查，但 `fmt.Errorf("%v; %w", err1, err2)` 这类把 `err1` 仅写成文本的包装无法恢复其语义，只能依赖 `%w` 保留的那一条。

## 文案注册表

```go
reg.RegisterErrorMessage(errorx.CodeInvalidParam, "参数不合法")
reg.RegisterErrorMessages(map[errorx.BizCode]string{...})
reg.UnregisterErrorMessage(errorx.CodeInvalidParam)
reg.ResetErrorMessages()
reg.Message(errorx.CodeInvalidParam)
```

未注册时回退到内置文案；无内置文案的错误码按分类返回默认提示：`2xxxx` 为“内部服务错误”，`3xxxx` 为“依赖服务异常，请稍后重试”，`4xxxx` 为“操作失败”；其余错误码按 `HTTPStatus()` 兜底（5xx 为“内部服务错误”，否则为“请求参数有误”）。

> 错误码文案/HTTP 状态映射/logger/autoLog 都属于 Registry 实例，不再是进程级全局状态。测试可以创建独立 Registry，或使用 `reg.ResetHTTPStatuses()`、`reg.ResetErrorMessages()`、`reg.SetAutoLog(true)` 重置。

传入空字符串等同注销该错误码的自定义文案（恢复内置文案），不会用空串遮蔽内置提示。

## 更新错误码的约定

新增或调整错误码时，请同步以下位置，避免映射漂移：

1. [code.go](code.go)：常量定义 + `builtinHTTPStatus` 精确映射（如涉及特殊状态码）；新增内部编程错误时归入 `2xxxx`，不要归入 `4xxxx`。
2. [message.go](message.go)：默认文案（若需要）。
3. 测试：`code_test.go` 的映射表与消息表断言；若涉及 GORM 内建文案，还需同步 `db_test.go` 的本地 sentinel 表，并确认 `internal/gormcontract` 的契约测试通过。

> 别名（如 `CodeRecordNotFound`）不可在 `switch` 或注册表中与规范码重复出现，否则会导致编译失败。

## 测试与基准

```bash
go test -race -cover ./...
go test -run '^$' -bench . -benchmem ./...
# GORM 文案契约（独立模块，仅在需要兼容 GORM 时运行）
(cd internal/gormcontract && go test ./...)
```

`errorx` 模块本身不依赖 gorm；`internal/gormcontract` 是独立 module（带 `replace ../..`），GORM 只出现在它的 `go.mod` 中，不会进入使用者的构建依赖图。

## 许可证

[Apache License 2.0](LICENSE)
