# db

`db` 是 `go-pkg` 的数据库访问辅助模块：连接池创建、统一操作包装（超时/慢查询/日志）、数据库错误映射，以及列表查询的分页/过滤/排序输入校验。

模块运行时依赖标准库、`errorx` 与 `github.com/jmoiron/sqlx`，**不依赖 GORM 或其他 ORM/驱动**；驱动由调用方通过空导入选择（例如 `github.com/go-sql-driver/mysql`）。

要求 Go 1.27 及以上。数据库映射从 errorx 拆分的迁移说明见 [errorx/CHANGELOG.md](../errorx/CHANGELOG.md)。

## 连接池

```go
import (
    "context"

    "github.com/keron-8620/go-pkg/db"
    _ "github.com/go-sql-driver/mysql"
)

sqlDB, err := db.NewDBContext(context.Background(), &db.DBConf{
    Type: "mysql",
    Dsn:  "user:pass@tcp(127.0.0.1:3306)/app?parseTime=true",
})
if err != nil {
    return err
}
defer func() { _ = db.CloseDB(sqlDB) }()
```

`NewDBContext` 会校验配置、创建连接池并立即 `PingContext` 一次（fail-fast），返回 `*sqlx.DB`（内嵌 `*sql.DB`，可直接使用 sqlx 的 `Get`/`Select`/`NamedExec` 等扩展方法；传给只接收 `*sql.DB` 的代码时使用 `.DB`）。池参数为 0 时使用默认值；传负数表示关闭该限制（等价于 `database/sql` 的 0）。

`ConnectTimeout` 控制启动时 `PingContext` 的超时：0（默认）使用 5s，负数表示不额外设置超时、完全由传入的 `ctx` 控制。这样即使调用方传入 `context.Background()`，配置错误或不可达的数据库也不会无限期阻塞启动。

## 操作包装

`RunDBOp` 统一处理超时、耗时统计、慢查询告警与错误日志，避免每个仓储方法重复样板代码：

```go
err := db.RunDBOp(ctx, logger, timeouts, slow, db.OpRead, "find user",
    func(ctx context.Context) error {
        return repo.Find(ctx, id, &user)
    },
    slog.String("user_id", id),
)
if db.IsRecordNotFound(err) {
    // 记录不存在
}
```

- `ReadTimeout` / `WriteTimeout` / `ListTimeout` 为 0 或负数时回退到 5s；
- 慢查询阈值只影响日志级别，不影响控制流；
- 失败时先调用 `MapError`，再按操作名包装日志与错误；
- 记录不存在使用 debug 日志，不输出 error 日志；
- 列表参数校验失败（包装 `ErrInvalidListOption`）使用 WARN 日志，不按 ERROR 计入故障指标；
- `kind` 必须是 `OpRead`/`OpWrite`/`OpList`，其他值会被直接拒绝并返回错误，不会静默按 read 处理。

## 分页、过滤与排序

仓储层的列表查询用 `ListOptions` 接收分页、过滤与排序输入。它们来自客户端，必须先用资源声明的
`[]ListFilterField` 白名单校验。**校验后的字段名、操作符和排序方向**可以拼进 SQL；**过滤值本身必须通过
占位符绑定**，不能把 `ListFilter.Value` 直接拼接或用 `fmt.Sprintf` 格式化进 SQL——`ValidateListFilters`
只做类型与 allowlist 校验，不做 SQL 转义。

```go
fields := []db.ListFilterField{
    {Name: "name", Type: db.ListFilterString,
        Ops: append(db.StringFilterOps(), db.NullFilterOps()...)},
    {Name: "status", Type: db.ListFilterInt,
        Ops: append(db.IntFilterOps(), append(db.SetFilterOps(), db.NullFilterOps()...)...)},
    {Name: "created_at", Type: db.ListFilterTime,
        Ops: append(db.TimeFilterOps(), db.NullFilterOps()...)},
}

opts := &db.ListOptions{
    Offset:   0,
    PageSize: 20,
    Filters: []db.ListFilter{
        {Field: "name", Op: db.ListFilterContains, Value: "alice"},
        {Field: "status", Op: db.ListFilterIn, Value: []int64{1, 2}},
    },
    OrderBy: "created_at desc, name asc",
}
if err := opts.Normalize(); err != nil { /* 400 */ }
if err := db.ValidateListFilters(opts.Filters, fields); err != nil { /* 400 */ }
if err := db.ValidateListOrder(opts.OrderBy, fields); err != nil { /* 400 */ }
```

```go
// 正确：过滤值走占位符；字段名/操作符/排序方向来自已校验的 allowlist。
query := "SELECT id, name FROM users WHERE name LIKE ?" // ? = "%" + keyword + "%"
args := []any{"%" + keyword + "%"}
if opts.OrderBy != "" {
    query += " ORDER BY " + opts.OrderBy // 已由 ValidateListOrder 限制为字段+asc/desc
}
rows, err := pool.QueryContext(ctx, query, args...)
```

- `PageSize` 为 0 时取 `DefaultPageSize`（20）；负数或超过 `MaxPageSize`（100）会被拒绝，不会静默改写；
- `ValidateListFilters` 会校验字段存在、操作符已在 `field.Ops` 中声明、值类型匹配，并拒绝超过
  `MaxFilterCount`（100）个 filter、以及单个 `in`/`not in` 超过 `MaxFilterInValues`（500）个元素；
- `contains` 只允许字符串字段，`>`、`>=`、`<`、`<=` 只允许数值/时间字段；`=`、`!=`、`in`、`not in`、
  `is null`、`is not null` 对所有类型通用；
- `ValidateListOrder` 复用同一份 `[]ListFilterField` 白名单：每个逗号分隔项只能是已声明字段，可带
  `asc`/`desc`，最多 `MaxOrderTerms`（8）项，其他 SQL 片段一律拒绝。`ListOptions.OrderBy` 在通过校验前**不能**拼进 SQL；
- JSON 请求体直接解码到 `ListFilter.Value`（类型为 `any`）时，整数会变成 `float64`、启用 `UseNumber` 时为
  `json.Number`；整数/无符号字段接受整数值的 `float64`/`json.Number`，小数会被拒绝。建议在传输层按字段类型
  解码，避免依赖运行时数值推断；
- `ListOptions.BaseConds` 只用于服务端可信条件（租户、行级范围等），绝不能放入客户端输入。

`ErrInvalidListOption` 包装的错误经 `MapError` 或 `RunDBOp` 会映射为 `errorx.CodeInvalidParam`
（HTTP 400），而不是兜底的 `CodeDBError`（HTTP 500）；调用方仍可用 `errors.Is(err, db.ErrInvalidListOption)`
判断。

## 数据库错误映射

```go
err := db.MapError(rawErr)               // 返回 error，保留已有 errorx 包装
mapped := db.DBRegistry.FromDBError(rawErr, "用户不存在") // 返回 *errorx.Error，可覆盖文案

if db.IsRecordNotFound(err) { ... }
if db.IsDuplicatedKey(err) { ... }
if db.IsForeignKeyViolated(err) { ... }
if db.IsCheckConstraintViolated(err) { ... }
if db.IsMissingWhereClause(err) { ... }
if db.IsInvalidTransaction(err) { ... }
```

映射顺序：

1. `err == nil` 或 typed-nil 返回 `nil`；
2. 错误链中已有 `*errorx.Error` 时保留原错误码与堆栈；`MapError` 原样返回该错误，`FromDBError` 返回链中最外层 `*errorx.Error`（非空 msg 覆盖时返回克隆并清空旧 `PublicMsg`）；`CodeOK` 按误用归一为 `CodeSystemError` 并补栈；
3. `Registry` 自定义 `DBErrorMapper`（通过 `NewRegistry(opts, mappers...)` 注入）；返回非零码且 `ok=true` 即命中。`NewRegistry` 会在用户 mapper 之后追加一个内置 mapper，把包装 `ErrInvalidListOption` 的列表参数错误映射为 `CodeInvalidParam`；
4. 实现 `errorx.BizCoder`（`BizCode() errorx.BizCode`）或 `errorx.ErrorCoder`（`ErrorCode() int`）的自定义错误；
5. `context.Canceled` / `context.DeadlineExceeded`；
6. `database/sql` 标准错误：`sql.ErrNoRows`、`sql.ErrTxDone`、`sql.ErrConnDone`；
7. 常见 ORM 内置错误文案（精确匹配，支持错误链与 `errors.Join`）；
8. 常见驱动原生文本（MySQL/PostgreSQL/SQLite 错误号、SQLSTATE、约束短语）；
9. 兜底为 `errorx.CodeDBError`。

```go
reg := db.NewRegistry(errorx.Options{}, func(err error) (errorx.BizCode, bool) {
    var ora oraError
    if errors.As(err, &ora) {
        return errorx.CodeDuplicatedKey, true
    }
    return 0, false
})
db.DBRegistry = reg // 仅在启动阶段替换；处理请求后不要修改
```

> `DBErrorMapper` 只在 `FromDBError` 与 `(*Registry).IsDBErrorCode` 中生效；包级 `IsRecordNotFound` 等辅助函数只使用内置规则。`IsDBErrorCode` 对已含 `*errorx.Error` 的错误只比较最外层 `Code()`，不会执行 mapper。
>
> 包级哨兵（`ErrRecordNotFound` 等）在包初始化时使用默认 `DBRegistry` 创建。运行期替换 `DBRegistry` 只影响之后 `FromDBError`/`MapError` 的新映射，不会改变已有哨兵的文案与状态；如需自定义文案，请在替换 Registry 后自行创建对应错误，而不要依赖哨兵的文案。
>
> 包级 `Is*` 也会识别尚未 `MapError` 的原始错误（如 `sql.ErrNoRows`、驱动文本），适合在仓储层直接判断。
>
> 为避免误伤普通业务错误，ORM 文案只做整串精确匹配；驱动规则只保留错误号、SQLSTATE、`unique constraint failed` 等强特征。

## 测试

```bash
go test -race -cover ./...
go test -run '^$' -bench . -benchmem ./...
go test -tags integration ./...   # 真实 SQLite 驱动，无需外部服务
```

集成测试使用 `modernc.org/sqlite`（纯 Go，无需 CGO/服务端），只在 `integration` build tag 下编译；
默认构建和模块运行时依赖不受影响。集成测试覆盖真实连接、查询、唯一约束/检查约束错误映射与 400 透传。
