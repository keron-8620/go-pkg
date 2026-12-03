# errorx 变更记录

## Unreleased

### 新增

- 新增可注入的 `Registry` / `Options`：错误码文案、HTTP 状态映射、logger 与 autoLog
  都归属 Registry 实例，不再有包级可变状态。`NewRegistry` 支持在启动时注入
  `Messages`/`HTTPStatuses`/`Logger`/`DisableAutoLog`；Registry 提供
  `Register*`/`Unregister*`/`Reset*`、`Message`/`HTTPStatus`、`New`/`Errorf`/
  `NewWithStack`/`ErrorfWithStack`/`Wrap`/`Wrapf`、`FromDBError`、
  `RespondWithError`、`Recover`/`RecoverWithFilter` 等方法。
- 新增 `(*Error).HTTPStatus()`：错误创建时把 Registry 解析后的 HTTP 状态固化到
  错误自身，之后修改 Registry 不会改变已存在错误的响应状态。
- 新增 `PublicMsg()` 读取方法与 `WithPublicMessage` 方法：分离日志/诊断用的 `Msg()` 与
  返回给客户端的公开文案。
- 新增 `RecoverWithFilter`：按 `filter(any) bool` 决定 panic 是转换为 `CodePanic` 还是
  继续向上传播；默认 `Recover` 仍捕获全部 panic。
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

### 变更

- **破坏性**：移除包级 `New`/`Errorf`/`Wrap`/`Wrapf`/`FromDBError`/`RespondWithError`/
  `Recover`/`RecoverWithFilter`/`SetLogger`/`SetAutoLog` 与 `Register*`/`Unregister*`/
  `Reset*`/`GetErrorMessage`；请先 `reg := errorx.NewRegistry(errorx.Options{})`，再调用
  `reg.New`/`reg.FromDBError`/`reg.RespondWithError` 等方法。
- **破坏性**：移除 `BizCode.Message()`、`BizCode.HTTPStatus()`、`BizCode.Error()`/
  `Errorf()`/`ErrorWithStack()`/`ErrorfWithStack()`；默认文案/状态请用
  `reg.Message(code)`/`reg.HTTPStatus(code)`，构造请用 `reg.New`/`reg.Errorf`。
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
  敏感错误的 `Data` 恒为 `null`，`Details()` 只在非敏感错误返回。即使把敏感码自定义
  映射为 4xx，也不会泄漏 Msg/Details。
- 3xxxx 中的缓存/消息队列错误（`CodeCacheError`/`CodeMQError`）由 502 改为 503；
  其余外部依赖错误仍为 502，超时类仍为 504。
- `RespondWithError` 对非 `*Error` 的 `context.Canceled` / `context.DeadlineExceeded`
  分别返回 499 / 504，而不是统一 500。
- `Recover` / `RecoverWithFilter` / `RespondWithError` 在包内构造错误时不再抓取只会
  指向 `http.go` 的调用栈；真实 panic 栈保存在 `metadata["stack"]`。
- `(*Registry).RegisterHTTPStatus` 只接受 400–599 的错误响应状态码；2xx/3xx 与
  204/205/304 等不携带响应体的状态码一律拒绝，非法值忽略并记录 Warn。
- `(*Registry).FromDBError` 对 `CodeOK` 归一为 `CodeSystemError`；传入 msg 覆盖时清空旧 `PublicMsg()`。
- `Registry.FromDBError` 文档明确：错误链中已有 `*Error` 保留原始堆栈（无栈也不补栈），
  只有新建错误才抓栈。
- `go.mod` 的 Go 版本下限由 1.26.0 降至 1.24.0（`errors.AsType` 改用 `errors.As`；基准测试保留 `testing.B.Loop`）。

### 修复

- `(*Error).UnmarshalJSON` 在 nil 接收者上直接返回 nil，不再 panic；与 `*Error`
  其余 nil-safe 方法保持一致。
- `(*Error).UnmarshalJSON` 只接受正数码值：`{"code":0}`、负数与缺失 `code` 返回
  错误且不修改接收者；未知正数码按原样恢复。
- `Registry.FromDBError` 把 typed-nil 错误（接口非 nil、底层指针为 nil）按无错误
  处理，返回 nil，不再映射成携带空 cause 的 `CodeDBError`。
- `Clone`/`WithDetails`/`WithMetadata` 的深拷贝补上 map key：key 为指针或结构体时
  不再与源错误共享，避免调用方修改 key 指向的数据反向污染错误状态。
- GORM 文本匹配改为递归遍历错误链，支持 `errors.Join` 的多错误展开；规则切片改为包级
  变量，避免每次调用重新分配。
- 驱动错误匹配不再只看最外层文本，可识别被 `fmt.Errorf("...: %w", driverErr)` 包装的
  错误；同时保留对原生错误号/SQLSTATE 的强特征匹配。
- `WithDetails`/`WithField`/`WithMetadata` 在写入时深拷贝调用方传入的容器，
  `Details()`/`Metadata()` 返回深拷贝；嵌套 map/slice/指针及循环引用均被隔离，
  避免外部修改反向污染错误内部状态。
- `WithCause` 仅在目标错误码需要堆栈且当前没有堆栈时抓栈，不再覆盖更早的现场。
- `RespondWithError` 在响应上下文为 nil 时记录错误日志，不再静默丢弃。
- 修正文档与实际行为不一致：`Error` 的接口描述（`Unwrap`/`Is` 方法 + `fmt.Formatter`
  + `slog.LogValuer`）、README 中未知错误码的兜底文案、`doc.go` 中 5xx 文案优先级；
  README 补充直接 JSON 序列化的脱敏说明与 4xx `Details()` 警告。
- 明确 `Registry.New` / `Registry.FromDBError` 的变参/文案语义：只使用第一个参数 `msg[0]`，
  为空串时使用默认文案，多余参数忽略。
- 文档修正：README 响应示例补 `"data": null`、说明 `IsCode`/`Codes` 的 64 层截断行为；
  `WithDetails` 增补敏感数据与循环引用警告；
  `newError`/`Errorf`/`Wrap`/`WithCause` 注释补充“未知 5xx 码同样抓栈”。
- 对齐 `MarshalJSON` 与 `RespondWithError` 对误用 `CodeOK` 的处理：两者均输出
  `CodeSystemError`，不会出现 `{"code":0,"msg":"ok"}` 的成功响应。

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
- `FromDBError` 收到 typed-nil 错误时现在返回 `nil`；此前会得到 `CodeDBError`。

### 测试与工程

- 包内测试不再通过 `helpers_test.go` 模拟已删除的包级 API，统一直接调用
  `Registry` 方法；新增 `api_test.go`（`package errorx_test`）黑盒覆盖公开接口。
- 根 `Makefile` 的模块发现改用 `find` 递归查找 `go.mod`，不再受通配符目录深度限制；
  `make test/lint` 会覆盖 `errorx/internal/gormcontract`，此前仅在 CI 中单独执行。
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
  与 `FromDBError`/`RespondWithError` 使用 Registry 配置的回归测试。
- 新增 `Error` 值/嵌套结构体值序列化的脱敏回归测试（值接收者 `MarshalJSON` 统一脱敏），
  以及 `UnmarshalJSON`、`SetLogger`、`Code()` 等访问器、503 映射的回归测试。
- 契约测试继续使用真实 GORM v1.31.2 的 23 个 sentinel 钉住文案。
- 覆盖率保持 100%，CI 覆盖率门槛由 90% 提升至 100%；通过 `go test -race`、`go vet`、
  `gofmt`、`go mod tidy -diff` 与 linux/386、windows/amd64、darwin/arm64、linux/arm64
  交叉编译。`golangci-lint` 由 CI 以 v2.15.0 执行；本机未安装时不把它计为本地验证结果。
- CI 为 errorx 模块自身增加 `go mod tidy -diff` 校验，并对既有 `FuzzFromDBError`
  执行短时 fuzz 冒烟。
