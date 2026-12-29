# errorx

`errorx` 是一个结构化业务错误处理包，提供错误码分段、错误包裹与堆栈记录、Web 统一响应与 panic 兜底能力。

运行时零重依赖：包本身不 `import` `net/http`（HTTP 状态码使用本地常量），运行时只依赖标准库，因此 CLI 等场景不会被迫把 Web 框架或数据库驱动编译进二进制。数据库错误映射已拆分到独立模块 [`db`](../db/README.md)，errorx 主包不再包含任何数据库相关实现。

```go
import "github.com/keron-8620/go-pkg/errorx"

reg := errorx.NewRegistry(errorx.Options{}) // 应用启动时创建，按需注入 Options
// Registry 含锁与 atomic 状态，创建后请始终传递同一 *Registry，不要按值复制。
```

要求 Go 1.24 及以上（基准测试使用 `testing.B.Loop`；运行时只依赖标准库，不依赖 Web 框架或 ORM）。变更记录见 [CHANGELOG.md](CHANGELOG.md)。

## 特性

- **统一的错误码体系**：7 位数字编码 `XSSSNNN`，首位 `X` 区分客户端错误、服务端错误、外部依赖错误和业务规则错误，中间 3 位 `SSS` 为服务号，最后 3 位 `NNN` 为服务内序号。
- **错误码 ↔ HTTP 状态码映射**：内置错误码使用显式映射表，未登记码按类别兜底，并支持按 Registry 实例注册/注销/重置自定义映射。
- **错误包裹**：`Wrap`/`Wrapf` 保留底层 cause，支持 `errors.Is`/`errors.As`/`errors.Join` 语义。
- **按需堆栈**：服务端错误与外部依赖错误自动记录调用栈，客户端错误零额外开销；栈顶帧指向业务调用方，不包含包内部帧。
- **可读输出**：`*Error` 的 `Error()`、`%v`、`%+v`、`%#v`、`%q` 以及 `slog.LogValuer` 友好；`Error` 值也实现安全的 `String()`，`%v` 不会反射泄漏内部字段，`%#v` 只显示内部指针。文本动词支持宽度/精度；**`*Error`** 的整数动词（`%d`/`%x` 等）直接输出业务错误码，便于日志按码检索（`Error` 值只实现 `String()`，整数动词仍按结构体打印）。
- **Web 集成**：`(*Registry).RespondWithError` 输出统一响应体，支持公开/内部文案分离（`WithPublicMessage`），5xx 自动记录日志；`Recover`/`RecoverWithFilter` 将 panic 转换为 500 响应。

## 错误码分段

7 位编码 `XSSSNNN`：首位 `X` 区分大类，中间 3 位 `SSS` 为服务号，最后 3 位 `NNN` 为服务内序号。`SSS=000` 保留给 errorx 内置错误码，`001`–`999` 由各业务服务自行划分。类别只由 `X` 决定，与服务号无关：同一服务可以在不同 `X` 下定义客户端、服务端等类别的错误码。

| 区间 | 含义 | HTTP 映射 |
| --- | --- | --- |
| `0` | 成功 | 200 |
| `1xxxxxx` | 客户端错误 | 默认 400；内置码按语义显式映射 401/403/404/405/408/409/413/415/429/499 |
| `2xxxxxx` | 服务端内部错误 | 默认 500；内置码显式映射 501、504 |
| `3xxxxxx` | 外部依赖错误 | 默认 502；内置缓存/消息队列为 503、网关超时为 504 |
| `4xxxxxx` | 业务规则错误 | 默认 400；内置冲突类为 409、前置条件为 412 |

内置错误码的 HTTP 状态由 `builtinHTTPStatuses` 显式指定；业务服务自定义的码没有登记时按类别兜底，需要 401、403、404、409、412、429 等具体状态时通过 `RegisterHTTPStatus` 为具体码注册。

常用错误码：

| 错误码 | 常量 | 说明 | HTTP |
| --- | --- | --- | --- |
| 1000001 | `CodeInvalidParam` | 参数校验失败 | 400 |
| 1000004 | `CodeValidationFailed` | 参数验证错误 | 400 |
| 1000021 | `CodeUnauthorized` | 未登录或凭证无效 | 401 |
| 1000031 | `CodeForbidden` | 无权限访问 | 403 |
| 1000041 | `CodeResourceNotFound` | 资源不存在 | 404 |
| 1000042 | `CodeMethodNotAllowed` | 请求方法不允许 | 405 |
| 1000043 | `CodeRequestTimeout` | 请求超时 | 408 |
| 1000044 | `CodeResourceAlreadyExists` | 资源已存在或冲突 | 409 |
| 1000045 | `CodeRequestBodyTooLarge` | 请求内容过大 | 413 |
| 1000046 | `CodeUnsupportedMediaType` | 不支持的媒体类型 | 415 |
| 1000047 | `CodeTooManyRequests` | 请求过于频繁/限流 | 429 |
| 1000051 | `CodeCanceled` | 操作取消（客户端主动断开） | 499 |
| 2000001 | `CodeSystemError` | 系统繁忙 | 500 |
| 2000002 | `CodeDBError` | 数据服务异常 | 500 |
| 2000003 | `CodePanic` | 服务内部崩溃 | 500 |
| 2000006 | `CodeNoContext` | 上下文为空（内部漏传） | 500 |
| 2000041 | `CodeNotImplemented` | 功能未实现 | 501 |
| 2000042 | `CodeTimeout` | 请求处理超时 | 504 |
| 2000043 | `CodeDeadlineExceeded` | 操作超时 | 504 |
| 3000001 | `CodeExternalError` | 依赖服务异常 | 502 |
| 3000011 | `CodeCacheError` | 缓存服务异常 | 503 |
| 3000012 | `CodeMQError` | 消息队列异常 | 503 |
| 3000021 | `CodeGatewayTimeout` | 网关上游超时 | 504 |
| 4000001 | `CodeBusinessError` | 业务处理失败 | 400 |
| 4000011 | `CodeOperationNotAllowed` | 当前状态不允许此操作 | 409 |
| 4000012 | `CodeOptimisticLockFailed` | 数据已被修改/版本冲突 | 409 |
| 4000014 | `CodeDuplicatedKey` | 唯一性约束冲突 | 409 |
| 4000015 | `CodeForeignKeyViolated` | 外键约束冲突 | 409 |
| 4000016 | `CodeCheckConstraintViolated` | 检查约束冲突 | 409 |
| 4000021 | `CodePreconditionFailed` | 业务前置条件不满足 | 412 |

- `CodeDeadlineExceeded`（`2000043`）与 `CodeNoContext`（`2000006`）属于服务端错误，自动抓栈并按 5xx 处理。
- 数据访问层使用方式错误（如缺少 where 条件、主键未设置、无效字段等，`2000021`–`2000030`）属于服务端编程错误，按 `2xxxxxx`（500 + 抓栈）处理，不应伪装成 `4xxxxxx` 客户端错误。业务层可通过 `db.MapError` 将数据库错误映射到这些码。
- 完整的错误码清单见 [code.go](code.go) 与 [message.go](message.go)。

## 快速开始

```go
// 创建 Registry（可注入文案、状态映射、logger、autoLog 与抓栈策略）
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

- `IsCode`/`Codes` 沿 `Unwrap`/`errors.Join` 遍历错误链，最多 64 层且一次遍历最多访问 256 个节点：循环、异常深的错误链或多分支 `Unwrap() []error` 的指数级展开会被截断（`IsCode` 按未命中处理，`Codes` 返回已收集部分），不会挂死或耗尽资源；正常业务错误链远低于该上限。
- `FromError` 只返回错误链中最外层的 `*Error`，`Codes` 会枚举链上全部业务错误码（按出现顺序去重）。
- `WithDetails` 会在传入时深拷贝明细；`Details()` 返回的也是深拷贝。覆盖 map/slice/指针/数组与结构体的导出字段；结构体的未导出字段是有意例外（保持浅拷贝），避免破坏 `time.Time` 等标准库类型。克隆切片的容量会收缩为 `len`（避免把 `len` 之外的隐藏尾部一并零填充、也避免按原 `cap` 放大内存），需要保留容量的类型请实现 `DeepCopier`。实现了 `DeepCopier`（`DeepCopy() any`）的值由自身决定复制方式；`error` 值按原样保留，以维持 `errors.Is`/`errors.As` 身份。注意 map 的 key 同样会被深拷贝：若 key 为指针类型，克隆后的 map 无法再用原指针查到条目；需要保留 key 身份的 map 请使用实现 `DeepCopier` 的包装类型自行控制复制策略，或改用值/字符串作为 key。非敏感错误（4xx 业务/客户端错误）的明细会原样返回客户端；2xxxxxx/3xxxxxx、未知码与自定义 5xx 一律不返回。明细会原样进入 JSON 响应，因此必须是可 JSON 序列化的数据（不要放入 func/chan 或仅含未导出字段的类型）。`*Error` 的 `%+v`/slog 仍会展示明细用于日志，请勿放入敏感数据。`slog.LogValue` 每次调用也会复制非空 `details`/`metadata` 以隔离 handler；高频日志路径上应避免放入过大的明细。若未导出字段承载可变或敏感数据，请实现 `DeepCopier` 或避免放入明细。

### 错误码方法

```go
code := errorx.CodeInvalidParam
code.Int()                 // 1000001
code.String()              // "1000001"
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
| `2xxxxxx` 服务端错误 | ✅ | 需要定位内部异常 |
| `3xxxxxx` 外部依赖错误 | ✅ | 需要定位依赖调用点 |
| `1xxxxxx` 客户端错误 | ❌ | 高频路径，避免性能开销 |
| `4xxxxxx` 业务规则错误 | ❌ | 业务分支，通常无需堆栈 |
| 其他映射为 `5xx` 的未知码 | ✅ | 例如 `BizCode(5999999)`，按服务端错误处理 |

- 栈顶帧为**业务调用方**（`Registry.Wrap`、`Registry.WrapAt` 等包内方法不会出现在栈中）。
- 堆栈保存在 `*Error` 自身（仅存 PC 列表，`Stack()` 时才解析为文本）；`Wrap`/`Wrapf`/`WithCause` 仅在目标错误码需要堆栈且当前没有栈时记录调用栈，避免覆盖更早的现场。
- `CodeDeadlineExceeded`（`2000043`）通常来自服务端处理或下游超时；`CodeNoContext`（`2000006`）语义是内部漏传 context。两者已归入 `2xxxxxx`（500 + 抓栈），不需要额外例外。
- 未落入 `1xxxxxx`–`4xxxxxx` 的未知错误码按 `HTTPStatus()` 兜底：映射为 `5xx` 时同样自动抓栈（如 `BizCode(5999999)`），避免“状态 500 却没有调用栈”。
- cause 原样保留，不修改底层错误，`errors.Is`/`errors.As` 可正常穿透。`Wrap`/`Wrapf`/`WrapAt` 对 nil 或 typed-nil（接口非 nil、底层指针为 nil）cause 返回 nil；`WithCause` 对 nil/typed-nil 返回原实例（不创建副本）。
- 可显式记录：`reg.NewWithStack`、`reg.ErrorfWithStack`、`(*Error).WithStack`。
- 全局关闭自动抓栈：`errorx.NewRegistry(errorx.Options{DisableStackCapture: true})`。关闭后服务端错误、依赖错误、未知 5xx 以及 `WithCause` 的补栈都不再抓栈；`NewWithStack`/`ErrorfWithStack`/`WithStack` 仍然强制抓栈，适合高频服务端错误路径或已在入口统一采集堆栈的场景。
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
{"code": 1000041, "msg": "请求的资源不存在", "data": null}
{"code": 1000004, "msg": "参数验证错误", "data": ["email invalid", "age must be positive"]}
```

- `ResponseContext.AbortWithStatusJSON` 的 `jsonObj` 是公开结构体 `errorx.ErrorResponse`（字段 `code`/`msg`/`data`），可直接交给框架序列化（Gin 等可直接传入），也可按该类型断言读取字段；不要断言为 `map[string]any`。`jsonObj` 的 `data` 字段对非敏感错误携带 `Details()`，其余情况为 `null`。
- 非 `*Error` 的错误按以下顺序映射：先识别 `context.Canceled` / `context.DeadlineExceeded`，分别映射为 `CodeCanceled`（499）和 `CodeDeadlineExceeded`（504），避免把客户端取消或超时误报成系统繁忙；其次识别错误链上实现了 `BizCoder`（`BizCode() BizCode`）或 `ErrorCoder`（`ErrorCode() int`）的错误，`BizCoder` 优先，声明 `CodeOK` 视为未声明并继续尝试下一种接口，typed-nil 实现被忽略；其余统一按 `CodeSystemError`（500）返回。这些兜底不会在包内抓取只会指向 `http.go` 的调用栈，原始错误仍作为 cause 记录。
- 响应体 `msg` 的取值顺序：`PublicMsg()` > 敏感错误固定安全文案（`系统繁忙，请稍后重试`）> 非敏感错误的 `Msg()`。敏感错误包括 2xxxxxx、3xxxxxx、未知码、以及最终映射为 5xx 的错误；即使把 `CodeDBError` 自定义映射成 400，也不会把 SQL/下游地址/数据库细节写回客户端。敏感错误的响应 `data` 恒为 `null`；但 `Details()`/`Metadata()` 访问器不做敏感判断，仍返回内部明细，完整信息应仅用于日志/排障，请勿在其中放入敏感数据。
- 直接 `json.Marshal(err)` 或 `c.JSON(status, err)` 也会走 `Error.MarshalJSON`，与 `RespondWithError` 使用同一套脱敏规则（`msg` 采用公开文案，且不输出 `metadata`、`cause` 与调用栈）；推荐仍然使用 `RespondWithError`，避免自己计算 HTTP 状态码。敏感错误即使被自定义为 4xx，`msg`/`data` 仍会被抑制；非敏感错误的明细会原样返回给客户端，请勿放入敏感数据。`MarshalJSON` 定义在值接收者上，`*Error` 与 `Error` 值都会脱敏；`json.Marshal((*Error)(nil))` 输出 `null`，但直接调用 nil 指针的 `.MarshalJSON()` 会 panic。
- 误用 `CodeOK` 调用 `RespondWithError` 或直接 `json.Marshal(err)` 时按 `CodeSystemError`（500）处理，不会返回 200/code=0（`MarshalJSON` 为保证序列化无副作用，不额外记录日志）。
- `(*Error).UnmarshalJSON` 在 nil 接收者上返回明确错误（不 panic，也不再静默成功）；只恢复正数码值：`{"code":0}`、负数或缺失 `code` 会返回错误且不改动接收者；`msg`/`data` 不会从响应体恢复，读取完整响应请使用独立 DTO。解码得到的错误只含 `code`，`HTTPStatus()` 会按内置映射重新计算（自定义映射与显式状态不会随响应体传输），因此不要直接交给 `RespondWithError` 写回，除非确实希望按内置映射重新渲染；解码错误带内部标记，上述误用会记录一条 Warn 提示（状态按内置映射重算）。`Reclassify`/`ReclassifyAt` 会清除该标记并按新错误码重算状态。
- `Reclassify`/`ReclassifyAt` 返回深克隆并按当前 Registry 重算文案与 HTTP 状态，同时清空旧 `PublicMsg`；若原错误为敏感错误而目标码为非敏感错误，会清空 `Details`（`Metadata` 为内部诊断数据保持不变），防止内部明细随重分类进入公开响应。克隆不修改原实例。
- `Error` 值的 `String()` 对敏感错误只输出错误码，`(*Error).Error()` 仍包含 msg/cause（面向日志）；把错误交给 `fmt`/slog 时请按用途选择值或指针。
- 响应上下文 `c` 为 nil 或 typed-nil（接口非 nil、底层指针为 nil）时不静默丢弃错误，会通过当前 logger 记录一条 Error 日志；`Recover`/`RecoverWithFilter` 的 typed-nil 响应上下文同样视为空。
- 5xx 响应会自动通过当前 logger 记录一条错误日志（含 code、msg、cause；`*Error` 有调用栈时含 stack；非 `*Error` 的原始错误不会额外抓取包内栈）；可通过 `reg.SetAutoLog(false)` 关闭。零值 `Registry` 的 autoLog 默认开启，与 `NewRegistry(Options{})` 一致；`Options.DisableAutoLog` 或 `SetAutoLog(false)` 关闭。可用 `reg.SetLogger(logger)` 注入自定义 `*slog.Logger`，传入 `nil` 恢复 `slog.Default()`。
- `reg.Recover(c)` 捕获 panic 后返回 `CodePanic`（2000003/500），panic 信息与 `debug.Stack()` 存入错误元数据（不返回给客户端）；panic 现场会**始终**通过当前 logger 记录一次，不受 `SetAutoLog(false)` 影响（且不会重复记录 5xx 响应日志）。`RecoverWithFilter` 的 filter 返回 false 时保持原 panic 继续向上传播；`net/http.ErrAbortHandler` 是“中止响应”控制信号，不受 filter 影响、始终原样上抛（过滤掉它会把已中止的连接再写成 500）。`Recover` 同样通过错误文本识别该信号并上抛，因此包本身仍不 `import` `net/http`；识别依赖标准库文案，升级 Go 版本时契约测试 `TestErrAbortHandlerText_Contract` 会失败提醒同步（更换标准库实现时需同步 `errAbortHandlerText`）。

### 状态码映射

映射优先级：**自定义注册 > 内置显式映射 > 类别默认值**。注册时只接受 `400`–`599` 的状态码：错误响应不允许 2xx/3xx（会让客户端误判成功或触发重定向），204/205/304 也不携带响应体；非法值会被忽略并记录 Warn。未登记的错误码仍按所在类别使用默认状态：

| 错误码类别 | 默认 HTTP 状态码 |
| --- | --- |
| `1xxxxxx` 客户端错误 | 400 |
| `2xxxxxx` 服务端错误 | 500 |
| `3xxxxxx` 外部依赖错误 | 502 |
| `4xxxxxx` 业务规则错误 | 400 |
| 其他未知码 | 500 |

内置码通过 `builtinHTTPStatuses` 显式映射到具体状态，例如 `1000021` → 401、`1000041` → 404、`1000047` → 429、`2000041` → 501、`2000043` → 504、`3000011` → 503、`4000011` → 409、`4000021` → 412。业务服务错误码（`SSS=001–999`）只需遵守类别默认状态；需要 401/403/404/409/412/429 等具体状态时用 `RegisterHTTPStatus` 注册。

运行时自定义：

```go
reg.RegisterHTTPStatus(errorx.BizCode(4_001_001), http.StatusTeapot)
reg.RegisterHTTPStatuses(map[errorx.BizCode]int{errorx.CodeInvalidParam: http.StatusUnprocessableEntity})
reg.UnregisterHTTPStatus(errorx.BizCode(4_001_001))
reg.ResetHTTPStatuses() // 恢复内置映射
```

## 数据库错误映射

数据库错误映射不在 errorx 主包中实现。请使用独立模块 [`github.com/keron-8620/go-pkg/db`](../db/README.md)：

```go
import "github.com/keron-8620/go-pkg/db"

if err := db.MapError(rawErr); db.IsRecordNotFound(err) {
    // ...
}
```

`db` 依赖 `github.com/jmoiron/sqlx`（基于 `database/sql`），不依赖 GORM 或其他 ORM。

## 文案注册表

```go
reg.RegisterErrorMessage(errorx.CodeInvalidParam, "参数不合法")
reg.RegisterErrorMessages(map[errorx.BizCode]string{...})
reg.UnregisterErrorMessage(errorx.CodeInvalidParam)
reg.ResetErrorMessages()
reg.Message(errorx.CodeInvalidParam)
```

未注册时回退到内置文案；无内置文案的错误码按分类返回默认提示：`2xxxxxx` 为“内部服务错误”，`3xxxxxx` 为“依赖服务异常，请稍后重试”，`4xxxxxx` 为“操作失败”；其余错误码按 `HTTPStatus()` 兜底（5xx 为“内部服务错误”，否则为“请求参数有误”）。

> 错误码文案/HTTP 状态映射/logger/autoLog 都属于 Registry 实例，不再是进程级全局状态。零值 `Registry` 同样可用：logger 使用 `slog.Default()`，autoLog 默认开启（与 `NewRegistry(Options{})` 一致），映射表按需初始化；但 Registry 含锁与 atomic 状态，创建后不要按值复制。测试可以创建独立 Registry，或使用 `reg.ResetHTTPStatuses()`、`reg.ResetErrorMessages()`、`reg.SetAutoLog(true)` 重置。

传入空字符串等同注销该错误码的自定义文案（恢复内置文案），不会用空串遮蔽内置提示。

## 更新错误码的约定

新增或调整错误码时，请同步以下位置，避免映射漂移：

1. [code.go](code.go)：按 `XSSSNNN` 分配常量；errorx 内置码使用 `SSS=000`，业务服务请使用 `001–999` 的服务号。新增内部编程错误时归入 `2xxxxxx`，不要归入 `4xxxxxx`。内置码的具体 HTTP 状态在 `builtinHTTPStatuses` 中显式登记，未登记时按类别默认值兜底。
2. [message.go](message.go)：默认文案（若需要）。
3. 测试：`code_test.go` 的映射表与消息表断言；数据库错误映射规则由 `db` 模块的测试覆盖。

## 测试与基准

```bash
go test -race -cover ./...
go test -run '^$' -bench . -benchmem ./...
```

`errorx` 模块本身不依赖任何数据库驱动或 ORM。

## 许可证

[Apache License 2.0](LICENSE)
