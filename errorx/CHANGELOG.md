# errorx 变更记录

## [0.5.0] - 2026-12-29

### 变更

- **破坏性**：错误码统一改为 7 位 `XSSSNNN` 结构：首位 `X` 为错误类别，中间三位 `SSS`
  为服务号（`000` 保留给 errorx 内置码，`001`–`999` 由业务服务自行划分），末三位
  `NNN` 为服务内序号；类别只由 `X` 决定，与服务号无关。所有既有内置错误码的数值均发生
  变化（不保留旧数值）：
  - `1xxxxxx` 客户端错误（如 `CodeInvalidParam` = `1000001`、`CodeResourceNotFound` =
    `1000041`、`CodeTooManyRequests` = `1000047`、`CodeCanceled` = `1000051`）；
  - `2xxxxxx` 服务端错误（如 `CodeSystemError` = `2000001`、`CodeDBError` = `2000002`、
    `CodeNotImplemented` = `2000041`、`CodeTimeout` = `2000042`）；
  - `3xxxxxx` 外部依赖错误（如 `CodeExternalError` = `3000001`、`CodeCacheError` =
    `3000011`、`CodeGatewayTimeout` = `3000021`）；
  - `4xxxxxx` 业务规则错误（如 `CodeBusinessError` = `4000001`、`CodeOperationNotAllowed` =
    `4000011`、`CodePreconditionFailed` = `4000021`）。
- 仓库内 `db` 与 `remote` 的 `errorx` 依赖已升级到 `v0.5.0`（开发期通过本地
  `replace` 指向尚未发布的 v0.5.0；发布前移除 replace 并重新运行 `go mod tidy`）。
- **破坏性**：HTTP 状态不再由码值子段推导，改为 `builtinHTTPStatuses` 显式映射内置码；
  业务服务未登记的错误码按类别兜底（`1xxxxxx`/`4xxxxxx` → 400、`2xxxxxx` → 500、
  `3xxxxxx` → 502，其他未知码 → 500）。如需 401/403/404/409/412/429 等具体状态，使用
  `RegisterHTTPStatus` 为自定义码注册。
- **破坏性**：`CodeNoContext`（`10101` → `2000006`）与 `CodeDeadlineExceeded`
  （`10103` → `2000043`）归入 `2xxxxxx`，按服务端错误默认抓栈与脱敏；`CodeValidationFailed`
  调整为 `1000004`。
- **破坏性**：移除已废弃别名 `CodeRateLimitExceeded`（`CodeTooManyRequests`）与
  `CodeRecordNotFound`（`CodeResourceNotFound`）。
- `shouldCaptureStack` 移除 `CodeDeadlineExceeded`/`CodeNoContext` 特例，改由错误码分类
  统一判断。

### 修复

- `Reclassify`/`ReclassifyAt`：原错误为敏感错误而新错误码为非敏感错误时清空 `Details`，
  避免内部明细随重分类进入公开响应；`Metadata` 作为内部诊断数据保持不变。同时清除
  `UnmarshalJSON` 标记并按当前 Registry 重算状态。
- 零值 `Registry` 的 autoLog 默认开启，与 `NewRegistry(Options{})` 及文档保持一致；
  `Options.DisableAutoLog`/`SetAutoLog(false)` 仍可关闭。
- typed-nil 语义统一：`Wrap`/`Wrapf`/`WrapAt` 对 typed-nil cause 返回 nil，`WithCause`
  对 typed-nil 返回原实例；`RespondWithError`、`Recover`/`RecoverWithFilter` 将
  typed-nil `ResponseContext` 视为 nil；`isErrAbortHandlerPanic` 不再对 typed-nil error
  调用 `Error()`。
- `IsCode`/`Codes` 在 64 层深度上限外新增 `maxErrorChainNodes`（256）总访问节点上限，
  防止多分支 `Unwrap() []error` 的指数级展开耗尽时间/内存。
- `RespondWithError` 的兜底映射识别错误链上的 `BizCoder`/`ErrorCoder`：`BizCoder` 优先，
  声明 `CodeOK` 视为未声明并继续尝试下一种接口，typed-nil 实现忽略；context 错误映射
  优先于两者。
- 文档补充 map key 深拷贝限制：指针 key 在克隆 map 中失去原身份，需要保留 key 身份的
  map 请使用实现 `DeepCopier` 的包装类型或值/字符串 key。

### 测试与文档

- 更新全部测试中的硬编码错误码，新增 7 位编码区间/类别/默认状态断言（含服务号复用、
  未知类别码与未知 5xx 行为）。
- 新增/更新测试覆盖重分类脱敏、零值 Registry autoLog、typed-nil 入口、错误链节点上限、
  `BizCoder`/`ErrorCoder` 识别与解码标记清除。
- 同步更新 `doc.go`、`README.md`、根 README 示例与 `db` 模块测试注释中的错误码说明。

## [0.4.0] - 2026-12-08

### 新增

- 新增可注入的 `Registry` / `Options`：错误码文案、HTTP 状态映射、logger 与 autoLog
  都归属 Registry 实例，不再有包级可变状态。`NewRegistry` 支持在启动时注入
  `Messages`/`HTTPStatuses`/`Logger`/`DisableAutoLog`；Registry 提供
  `Register*`/`Unregister*`/`Reset*`、`Message`/`HTTPStatus`、`New`/`Errorf`/
  `NewWithStack`/`ErrorfWithStack`/`Wrap`/`Wrapf`/`WrapAt`、
  `RespondWithError`、`Recover`/`RecoverWithFilter` 等方法。
- 新增 `(*Error).HTTPStatus()`：错误创建时把 Registry 解析后的 HTTP 状态固化到
  错误自身，之后修改 Registry 不会改变已存在错误的响应状态。
- 新增 `PublicMsg()` 读取方法与 `WithPublicMessage` 方法：分离日志/诊断用的 `Msg()` 与
  返回给客户端的公开文案。
- 新增 `RecoverWithFilter`：按 `filter(any) bool` 决定其它 panic 是转换为 `CodePanic` 还是
  继续向上传播；`net/http.ErrAbortHandler` 不受 filter 影响、始终原样上抛；默认
  `Recover` 仍捕获全部其它 panic。
- 新增错误码 `CodeModelAccessibleFieldsRequired`、`CodeMissingWhereClause`、
  `CodePrimaryKeyRequired`、`CodeModelValueRequired`、`CodeSubQueryRequired`、
  `CodeInvalidData`、`CodeInvalidField`、`CodeEmptySlice`、`CodeInvalidValue`、
  `CodeInvalidValueOfLength`、`CodePreloadNotAllowed` 的服务端错误分类（2xxxx），
  ORM 使用方式错误按 500 + 调用栈处理。
- 错误格式新增 `%#v` 支持；文本/整数动词支持宽度、精度与标志。
- 新增 `Error.MarshalJSON`（值接收者）：直接 `json.Marshal(err)` / `c.JSON(status, err)`
  时与 `RespondWithError` 使用同一套公开文案与敏感错误脱敏规则，不会输出 metadata、
  cause 与调用栈；`*Error` 与 `Error` 值都走同一逻辑，误用 `CodeOK` 时同样按
  `CodeSystemError` 输出，不会产生 code=0。
- 新增 `Error` 值的安全 `String()`，并把 `Error` 改为只含一个未导出内部指针：
  `fmt`/`slog` 不再能通过值反射读取 metadata、cause、stack；`%#v` 只显示内部指针。
- 新增 `(*Error).UnmarshalJSON`：从 `{code,...}` 响应体恢复业务错误码，不恢复
  客户端不可见的内部诊断字段。
- 新增 `(*Registry).SetLogger(*slog.Logger)`：注入该 Registry 使用的 logger；传入 nil 恢复 `slog.Default()`。
- 新增 `CodeCacheError` / `CodeMQError` 的 503 精确映射，落实 3xxxx “502/503/504” 文档承诺。
- 新增 `(*Error).GoString`：`%#v` 输出可读的
  `errorx.NewRegistry(errorx.Options{}).New(...)` 构造表达式（4xx 可含
  `WithDetails`/`WithPublicMessage`），不再暴露 metadata、cause 与原始栈 PC；敏感错误
  省略 Details。
- 新增 `DeepCopier`（`DeepCopy() any`）深拷贝钩子：`WithDetails`/`WithField`/
  `WithMetadata`/`Clone` 优先调用实现者的复制逻辑；`error` 值保持原样，避免破坏
  `errors.Is`/`errors.As` 身份。
- 新增 `Options.DisableStackCapture`：全局关闭自动抓栈（显式 `NewWithStack`/
  `ErrorfWithStack`/`WithStack` 不受影响），用于高频服务端错误路径或入口已统一采集
  堆栈的场景。
- 新增 `(*Registry).WrapAt`：可指定栈跳过层数的错误包装，供其它包（如 `db`）把
  栈顶帧保持在业务调用方。
- 新增 `(*Registry).Reclassify` / `(*Registry).ReclassifyAt` 与 `(*Error).WithMessage`：
  支持在不丢失 cause 的前提下重算错误码/文案/HTTP 状态，并可覆盖内部文案同时清空旧
  公开文案。
- 导出通用接口 `BizCoder`（`BizCode() BizCode`）与 `ErrorCoder`（`ErrorCode() int`），
  供自定义错误体系接入分类；数据库相关实现已移至 `db` 模块。

### 变更

- **破坏性**：移除包级 `New`/`Errorf`/`Wrap`/`Wrapf`/`RespondWithError`/
  `Recover`/`RecoverWithFilter`/`SetLogger`/`SetAutoLog` 与 `Register*`/`Unregister*`/
  `Reset*`/`GetErrorMessage`；请先 `reg := errorx.NewRegistry(errorx.Options{})`，再调用
  `reg.New`/`reg.RespondWithError` 等方法。
- **破坏性**：移除 `BizCode.Message()`、`BizCode.HTTPStatus()`、`BizCode.Error()`/
  `Errorf()`/`ErrorWithStack()`/`ErrorfWithStack()`；默认文案/状态请用
  `reg.Message(code)`/`reg.HTTPStatus(code)`，构造请用 `reg.New`/`reg.Errorf`。
- **破坏性**：数据库错误映射整体迁移到独立模块 `github.com/keron-8620/go-pkg/db`。
  `errorx` 主包删除 `FromDBError`、`DBErrorMapper`、`Options.DBErrorMappers`、
  `Registry.IsDBErrorCode` 以及包级 `IsRecordNotFound`/`IsDuplicatedKey`/
  `IsForeignKeyViolated`/`IsCheckConstraintViolated`；请改用 `db.MapError`、
  `db.DBRegistry.FromDBError` 与 `db.Is*`。`errorx` 运行时不再依赖 `database/sql`。
- **破坏性**：`Error` 的 `Code`/`Msg`/`Details`/`PublicMsg` 字段改为未导出，读取请使用
  `Code()`/`Msg()`/`Details()`/`PublicMsg()`；直接写 `&errorx.Error{Code: ...}` 不再编译，
  请改用 `New`/`Errorf`/`With*` 构造。
- 破坏性：`CodeRateLimitExceeded` 的值由 10430 调整为 `CodeTooManyRequests`（10429）；
  `CodeRecordNotFound` 的值由 41001 调整为 `CodeResourceNotFound`（10404）。
- 破坏性：原 41005–41014 的编程错误码迁移为 21009–21018，HTTP 状态从 400 变为 500；
  依赖旧错误码数值的调用方需同步。
- 未落入 `1xxxx`–`4xxxx` 的未知错误码按 `HTTPStatus()` 兜底：映射为 5xx 时同样
  自动捕获调用栈（例如 `BizCode(59999)`）。`CodeNoContext`（10101）虽属 1xxxx，
  但语义是内部漏传 context，HTTP 状态改为 500 并抓栈。
- `Recover` / `RecoverWithFilter` 的 panic 现场日志不再受 `SetAutoLog(false)` 影响：
  panic 值与 `debug.Stack()` 始终通过当前 logger 记录；panic 响应路径不再
  重复记录一条 5xx 错误日志。
- `IsCode` / `Codes` 增加错误链遍历深度上限（64），循环 `Unwrap` 实现会被截断，
  不再有挂死风险。
- 敏感错误（2xxxx、3xxxx、未知码、最终映射为 5xx 的错误）使用固定安全文案
  `系统繁忙，请稍后重试`（未设置 `PublicMsg()` 时），不再使用错误码内置文案或 `Msg()`；
  敏感错误的响应 `Data` 恒为 `null`；`Details()`/`Metadata()` 访问器本身不做敏感判断，
  仍返回内部明细，请勿放入敏感数据。即使把敏感码自定义映射为 4xx，也不会泄漏响应 msg/Data。
- 3xxxx 中的缓存/消息队列错误（`CodeCacheError`/`CodeMQError`）由 502 改为 503；
  其余外部依赖错误仍为 502，超时类仍为 504。
- `RespondWithError` 对非 `*Error` 的 `context.Canceled` / `context.DeadlineExceeded`
  分别返回 499 / 504，而不是统一 500。
- `Recover` / `RecoverWithFilter` / `RespondWithError` 在包内构造错误时不再抓取只会
  指向 `http.go` 的调用栈；真实 panic 栈保存在 `metadata["stack"]`。
- `(*Registry).RegisterHTTPStatus` 只接受 400–599 的错误响应状态码；2xx/3xx 与
  204/205/304 等不携带响应体的状态码一律拒绝，非法值忽略并记录 Warn。
- `go.mod` 的 Go 版本下限由 1.26.0 降至 1.24.0（`errors.AsType` 改用 `errors.As`；基准测试保留 `testing.B.Loop`）。
- **行为变更**：`RespondWithError` 传给 `ResponseContext.AbortWithStatusJSON` 的响应体
  由 `map[string]any` 改为公开结构体 `errorx.ErrorResponse`；自定义上下文可直接交给
  框架序列化，也可按 `errorx.ErrorResponse` 断言读取字段，但不要断言 `map[string]any`。

### 修复

- `matchErrorText`、`(*Error).LogValue`、`RespondWithError` 增加 typed-nil 防护：接口非 nil、
  底层指针为 nil 的错误不再触发空指针 panic 或被写成 500。
- `Recover` 对 `http.ErrAbortHandler` 继续上抛，不再把它吞掉并返回 500，保持 `net/http` 的中止语义
  （现按错误文本识别，包本身不 import net/http）。
- 文档修正：`Wrap(cause=nil)` 返回 nil（不创建错误；此前误写为返回非 nil）；
  `Clone` 的反射深拷贝无法安全复制 `sync.Mutex`/atomic 等含运行时状态的类型，
  需实现 `DeepCopier` 或不要放入 Details/Metadata。
- `Options.DisableStackCapture` 不再被 `(*Error).WithCause` 绕过：构造错误时把开关
  固化到错误自身（`Error` 不持有 Registry），`WithCause` 的补栈入口遵守同一策略；
  显式 `WithStack` 仍可强制补栈。
- `errorx` 不再 `import` `net/http`：`Recover` 改为按错误文本识别
  `net/http.ErrAbortHandler` 并原样上抛（文本由测试钉住），仅使用错误码/日志能力的
  CLI 不再被迫链接 net/http（实测单文件二进制约减少 3.9MB），恢复“运行时零重依赖”承诺。
- 文档补充：`(*Error).UnmarshalJSON` 明确解码后的错误只保留 code、
  自定义 HTTP 状态与 Msg 不会恢复，不应直接交给 `RespondWithError` 写回；
  `Options.DisableStackCapture` 的覆盖范围补充 `WithCause`。
- 修复 `UnmarshalJSON` 恢复未知非敏感自定义码（如 `45000`/`19999`）后再次序列化时 `msg` 为空的问题：
  无内置文案时回退到 `fallbackMessage` 的分类兜底文案。
- 文档修正：`Details()` 访问器不做敏感判断（脱敏只作用于响应 `data`）、5xx 自动日志的 stack 表述、
  `1xxxx` 抓栈例外（`CodeDeadlineExceeded` 与 `CodeNoContext`），以及未导出字段深拷贝的
  `DeepCopier` 提示。
- `(*Error).UnmarshalJSON` 在 nil 接收者上返回明确错误
  （`errorx: UnmarshalJSON called on nil *Error`），不再 panic，也不再静默成功。
- 修复深拷贝对同一底层数组切片的记忆键冲突：此前
  `WithDetails(arr[:1], arr[:2], arr[:3])` 会把后两个视图错误地还原为第一个视图的
  长度；现在按 `(类型, 数据指针, len, cap)` 区分。克隆切片的容量收缩为 `len`，
  避免把 `len` 之外的隐藏尾部一并零填充、也避免按原 `cap` 放大内存分配；需要保留
  容量的类型请实现 `DeepCopier`。
- 修正 `IsCode`/`Codes` 错误链遍历的深度边界：深度达到 64 层时截断，
  恰好 64 层可完整遍历。
- `LogValue` 传给 slog handler 的 `details`/`metadata` 改为副本，避免自定义 handler
  修改内部状态。
- `(*Error).UnmarshalJSON` 只接受正数码值：`{"code":0}`、负数与缺失 `code` 返回
  错误且不修改接收者；未知正数码按原样恢复。
- `Clone`/`WithDetails`/`WithMetadata` 的深拷贝补上 map key：key 为指针或结构体时
  不再与源错误共享，避免调用方修改 key 指向的数据反向污染错误状态。
- `WithDetails`/`WithField`/`WithMetadata` 在写入时深拷贝调用方传入的容器，
  `Details()`/`Metadata()` 返回深拷贝；嵌套 map/slice/指针及循环引用均被隔离，
  避免外部修改反向污染错误内部状态。
- `WithCause` 仅在目标错误码需要堆栈且当前没有堆栈时抓栈，不再覆盖更早的现场。
- `RespondWithError` 在响应上下文为 nil 时记录错误日志，不再静默丢弃。
- 修正文档与实际行为不一致：`Error` 的接口描述（`Unwrap`/`Is` 方法 + `fmt.Formatter`
  + `slog.LogValuer`）、README 中未知错误码的兜底文案、`doc.go` 中 5xx 文案优先级；
  README 补充直接 JSON 序列化的脱敏说明与 4xx `Details()` 警告。
- 明确 `Registry.New` 的变参/文案语义：只使用第一个参数 `msg[0]`，
  为空串时使用默认文案，多余参数忽略。
- 文档修正：README 响应示例补 `"data": null`、说明 `IsCode`/`Codes` 的 64 层截断行为；
  `WithDetails` 增补敏感数据与循环引用警告；
  `newError`/`Errorf`/`Wrap`/`WithCause` 注释补充“未知 5xx 码同样抓栈”。
- 对齐 `MarshalJSON` 与 `RespondWithError` 对误用 `CodeOK` 的处理：两者均输出
  `CodeSystemError`，不会出现 `{"code":0,"msg":"ok"}` 的成功响应。

- `RecoverWithFilter` 不再允许 filter 吞掉 `net/http.ErrAbortHandler`：abort 信号始终
  原样上抛（与 `Recover` 一致），filter 只作用于其它 panic，避免把已中止的连接再写成 500。
- `RespondWithError` 对由 `(*Error).UnmarshalJSON` 解码得到的错误记录 Warn：解码错误
  只含 code，HTTP 状态按内置映射重算（自定义 422 会漂移为 400），提示不要直接写回。
- 驱动文本兜底补齐不带错误号/SQLSTATE 的检查约束文案：MySQL 8
  `check constraint ... is violated`、PostgreSQL 旧版
  `check constraint ... of relation ... is violated`，不再退化为 `CodeDBError`。

### 迁移与兼容性注意

- 迁移到 Registry：把 `errorx.New(...)` 改为 `reg.New(...)`，
  `errorx.RespondWithError` 改为 `reg.RespondWithError`，`errorx.SetLogger` 改为
  `reg.SetLogger`；每个测试/业务模块可创建独立 Registry 隔离状态。
- 直接 JSON 序列化：`Error` 的 `MarshalJSON` 定义在值接收者上，`*Error` 与 `Error`
  值都输出与 `RespondWithError` 一致的响应体，`data` 键**始终存在**（无明细时为
  `null`）；`json.Marshal((*Error)(nil))` 输出 `null`，但直接调用 nil 指针的
  `.MarshalJSON()` 会 panic。
- `Error` 现在只含一个未导出内部指针：值本身不再可比较字段，`%#v` 只输出
  `errorx.Error{data:(*errorx.errorData)(...)}`；需要字段请使用访问器或 `*Error`。
- 日志告警：panic 导致的 5xx 响应不再输出 `responding with server error` 日志
  （只输出 `recovered panic` 现场与栈）；依赖前者的告警规则需改为匹配
  `recovered panic` 或 `code=20003`。
- `%#v` 不再输出 metadata、cause 与调用栈 PC；需要完整内部信息请使用 `%+v` 或
  `slog.LogValuer`。`Error` 值经 `fmt`/`slog` 只输出安全文本或内部指针；`*Error` 的
  `%+v`/slog 仍是诊断输出，可能包含明细。
- 未知 5xx 错误码（如 `BizCode(59999)`）现在会自动抓栈，构造时多一次栈捕获开销；
  仅影响未登记的自定义码。
- 反序列化：`UnmarshalJSON` 只恢复 `code`（且必须为正数），不会恢复 `msg`/`data`；
  如需读取完整响应体请按 `{code,msg,data}` 结构（或自定义 DTO）解析。
- `UnmarshalJSON` 对 nil 接收者现在返回非 nil 错误；此前会被静默忽略，依赖
  nil-safe 调用的代码需检查返回值。
- 自定义 `ResponseContext` 不要再对 `AbortWithStatusJSON` 的 `jsonObj` 做
  `map[string]any` 断言：它现在是 `errorx.ErrorResponse`，可直接交给框架序列化或按
  该类型断言；Gin 等适配器无需改动。

### 测试与工程

- 包内测试不再通过 `helpers_test.go` 模拟已删除的包级 API，统一直接调用
  `Registry` 方法；新增 `api_test.go`（`package errorx_test`）黑盒覆盖公开接口。
- 根 `Makefile` 的模块发现改用 `find` 递归查找 `go.mod`，不再受通配符目录深度限制；
  `make test/lint` 会覆盖所有模块。
- 文档明确 `Registry` 零值行为、结构体未导出字段深拷贝的例外，以及 `Error` 值与
  `*Error` 在敏感错误文本上的差异；CI lint 显式 `--config ../.golangci.yml`，并新增
  `FuzzUnmarshalJSON` 冒烟。
- 补充敏感错误文案/Details 脱敏、context 映射、`errors.Join`、CodeOK、PublicMsg 覆盖、
  状态码范围、nil context 日志等回归测试。
- 新增 Error 值 fmt/slog 防泄漏、深浅拷贝隔离、CodeNoContext 500/抓栈、自定义 4xx
  敏感错误脱敏、GoString 敏感错误省略 Details、typed-nil coder、克隆循环引用等回归测试。
- 新增直接 JSON 序列化（`MarshalJSON`）、`%#v` 内部字段脱敏、循环错误链、变参文案、
  未知 5xx 抓栈、panic 日志独立于 `autoLog` 的回归测试。
- 新增 Registry 注入/隔离、Options 校验、状态快照、并发注册、Registry 级 logger/autoLog
  与 `RespondWithError` 使用 Registry 配置的回归测试。
- 新增 `LogValue` 深拷贝成本的基准测试。
- 新增 `Error` 值/嵌套结构体值序列化的脱敏回归测试（值接收者 `MarshalJSON` 统一脱敏），
  以及 `UnmarshalJSON`、`SetLogger`、`Code()` 等访问器、503 映射的回归测试。
- 覆盖率保持 100%，CI 覆盖率门槛由 90% 提升至 100%；通过 `go test -race`、`go vet`、
  `gofmt`、`go mod tidy -diff` 与 linux/386、windows/amd64、darwin/arm64、linux/arm64
  交叉编译。`golangci-lint` 由 CI 以 v2.15.0 执行；本机未安装时不把它计为本地验证结果。
- CI 为 errorx 模块自身增加 `go mod tidy -diff` 校验，并对既有 fuzz 目标执行短时冒烟。
- 新增 `clone_test.go`、`hardening_fixes_test.go`、`primitives_test.go`，覆盖切片视图
  隔离、DeepCopier 与 error 身份、`DisableStackCapture`、64/65 层边界、LogValue 副本
  与 `WrapAt`/`Reclassify`/`WithMessage` 语义。
