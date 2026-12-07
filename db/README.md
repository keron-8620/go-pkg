# db

`db` 是 `go-pkg` 的数据库访问辅助模块：连接池创建、统一操作包装（超时/慢查询/日志）与数据库错误映射。

模块运行时只依赖标准库与 `errorx`，**不依赖 GORM、SQLX 或其他 ORM/驱动**；驱动由调用方通过空导入选择（例如 `github.com/go-sql-driver/mysql`）。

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

`NewDBContext` 会校验配置、创建连接池并立即 `PingContext` 一次（fail-fast）。池参数为 0 时使用默认值；传负数表示关闭该限制（等价于 `database/sql` 的 0）。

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
- 记录不存在使用 debug 日志，不输出 error 日志。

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
3. `Registry` 自定义 `DBErrorMapper`（通过 `NewRegistry(opts, mappers...)` 注入）；返回非零码且 `ok=true` 即命中；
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
```
