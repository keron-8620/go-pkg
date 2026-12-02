# errorx

`errorx` 是一个结构化业务错误处理包，提供错误码分段、错误包裹与堆栈记录、数据库错误映射、Web 统一响应与 panic 兜底能力。

```go
import "github.com/keron-8620/go-pkg/errorx"
```

## 特性

- **统一的错误码体系**：5 位数字编码，按首位区分客户端错误、服务端错误、外部依赖错误和业务规则错误。
- **错误码 ↔ HTTP 状态码映射**：内置映射、区间兜底，并支持运行时注册/注销/重置自定义映射。
- **错误包裹**：`Wrap`/`Wrapf` 保留底层 cause，支持 `errors.Is`/`errors.As`/`errors.Join` 语义。
- **按需堆栈**：服务端错误与外部依赖错误自动记录调用栈，客户端错误零额外开销；栈顶帧指向业务调用方，不包含包内部帧。
- **可读输出**：`Error()`、`%v`、`%+v`、`%q` 以及 `slog.LogValuer` 友好。
- **数据库错误映射**：识别 GORM `ErrRecordNotFound`、唯一键/外键/检查约束冲突及常见驱动的原生错误文本。
- **Web 集成**：`RespondWithError` 输出统一响应体，5xx 自动记录日志；`Recover` 将 panic 转换为 500 响应。

## 错误码分段

| 区间 | 含义 | 默认 HTTP |
| --- | --- | --- |
| `0` | 成功 | 200 |
| `1xxxx` | 客户端错误 | 400（部分精确映射，见下） |
| `2xxxx` | 服务端内部错误 | 500 |
| `3xxxx` | 外部依赖错误 | 502 |
| `4xxxx` | 业务规则错误 | 400（部分精确映射） |

常用错误码：

| 错误码 | 常量 | 说明 | HTTP |
| --- | --- | --- | --- |
| 10001 | `CodeInvalidParam` | 参数校验失败 | 400 |
| 10102 | `CodeCanceled` | 操作取消（客户端主动断开） | 499 |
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
| 30005 | `CodeGatewayTimeout` | 网关上游超时 | 504 |
| 40001 | `CodePreconditionFailed` | 业务前置条件不满足 | 412 |
| 40002 | `CodeOperationNotAllowed` | 当前状态不允许此操作 | 409 |
| 40003 | `CodeOptimisticLockFailed` | 数据已被修改/版本冲突 | 409 |
| 41002 | `CodeDuplicatedKey` | 唯一性约束冲突 | 409 |
| 41003 | `CodeForeignKeyViolated` | 外键约束冲突 | 409 |
| 41004 | `CodeCheckConstraintViolated` | 检查约束冲突 | 409 |

- `CodeRateLimitExceeded`（= `CodeTooManyRequests`）与 `CodeRecordNotFound`（= `CodeResourceNotFound`）为兼容保留的 **Deprecated 别名**，新代码请使用规范名。
- 完整的错误码清单见 [code.go](code.go) 与 [message.go](message.go)。

## 快速开始

```go
// 构造错误
err := errorx.New(errorx.CodeInvalidParam, "用户名不能为空")
err = errorx.CodeResourceNotFound.Error()               // 使用默认文案
err = errorx.CodeInvalidParam.Errorf("字段 %s 非法", "age")

// 包裹底层错误
err = errorx.Wrap(sqlErr, errorx.CodeDBError, "查询用户失败")
err = errorx.Wrapf(sqlErr, errorx.CodeDBError, "查询用户 %s 失败", id)

// 附加结构化信息
err = err.WithField("biz_id", "u-1").
	WithMetadata(map[string]any{"trace_id": "abc"}).
	WithDetails("email invalid")

// 判断与提取
if errorx.IsCode(err, errorx.CodeDBError) { ... }
bizErr, ok := errorx.FromError(err)   // 错误链中最外层的 *Error
codes := errorx.Codes(err)            // 错误链中全部业务错误码（按序去重）
```

### 错误码方法

```go
code := errorx.CodeInvalidParam
code.Int()                 // 10001
code.String()              // "10001"
code.Message()             // 默认文案或注册的自定义文案
code.IsClientError()       // true
code.IsServerError()       // false
code.IsDependencyError()   // false
code.IsBusinessError()     // false
code.HTTPStatus()          // 400
code.Error()               // *Error
code.Errorf("...")         // *Error
```

## 堆栈策略

| 错误码区间 | 自动记录堆栈 | 说明 |
| --- | --- | --- |
| `2xxxx` 服务端错误 | ✅ | 需要定位内部异常 |
| `3xxxx` 外部依赖错误 | ✅ | 需要定位依赖调用点 |
| `1xxxx` 客户端错误 | ❌ | 高频路径，避免性能开销 |
| `4xxxx` 业务规则错误 | ❌ | 业务分支，通常无需堆栈 |

- 栈顶帧为**业务调用方**（`Wrap` 等函数内部帧不会出现在栈中）。
- `Wrap`/`Wrapf`/`WithCause` 仅在目标错误码需要堆栈时，为 cause 附带调用栈。
- 可显式记录：`NewWithStack`、`ErrorfWithStack`、`(*Error).WithStack`、`code.ErrorWithStack`。
- 查看内置堆栈：`err.Stack()`（纯栈帧文本），或 `fmt.Sprintf("%+v", err)`。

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
		errorx.RespondWithError(c, err)
	}
}

// 中间件兜底 panic
func middleware(c framework.Context) {
	defer errorx.Recover(c)
	c.Next()
}
```

统一响应体：

```json
{"code": 10404, "msg": "请求的资源不存在"}
{"code": 10006, "msg": "参数验证错误", "data": ["email invalid", "age must be positive"]}
```

- 非 `*Error` 的错误统一按 `CodeSystemError`（500）返回。
- 5xx 响应会自动通过 `slog.Default()` 记录一条错误日志（含 code、msg、cause、stack）；可通过 `errorx.SetAutoLog(false)` 关闭。
- `errorx.Recover(c)` 捕获 panic 后返回 `CodePanic`（20003/500），panic 信息与 `debug.Stack()` 存入错误元数据（不返回给客户端）。

### 状态码映射

映射优先级：**自定义注册 > 精确匹配 > 区间兜底**。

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
| `CodeExternalError`/`CodeThirdPartyError`/`CodeRPCError` | 502 |
| `CodeNotImplemented` | 501 |

运行时自定义：

```go
errorx.RegisterHTTPStatus(errorx.BizCode(49999), http.StatusTeapot)
errorx.RegisterHTTPStatuses(map[errorx.BizCode]int{errorx.CodeInvalidParam: http.StatusUnprocessableEntity})
errorx.UnregisterHTTPStatus(errorx.BizCode(49999))
errorx.ResetHTTPStatuses() // 恢复内置映射
```

## 数据库错误映射

```go
err := errorx.FromDBError(dbErr)          // 使用规范码默认文案
err = errorx.FromDBError(dbErr, "用户不存在") // 覆盖文案

if errorx.IsRecordNotFound(err) { ... }
if errorx.IsDuplicatedKey(err) { ... }
if errorx.IsForeignKeyViolated(err) { ... }
if errorx.IsCheckConstraintViolated(err) { ... }
```

`FromDBError` 的行为：

1. `err == nil` 返回 `nil`。
2. 已是 `*Error` 时原样返回；传入 msg 时返回覆盖文案的副本（`Clone`）。
3. 识别实现 `BizCode() BizCode` / `ErrorCode() int` 接口的自定义错误。
4. 识别 `gorm.ErrRecordNotFound`、`sql.ErrNoRows` → `CodeResourceNotFound`。
5. 按常见驱动的原生错误文本识别唯一键、外键、检查约束冲突（MySQL/PostgreSQL/SQLite）。
6. 无法识别时兜底为 `CodeDBError`（数据服务异常）。

> 该文本匹配是 `db` 模块一级防护之外的二级兜底，新增数据库方言时需同步维护 [db.go](db.go) 与 `db/matchDriverConstraintError`。

## 文案注册表

```go
errorx.RegisterErrorMessage(errorx.CodeInvalidParam, "参数不合法")
errorx.RegisterErrorMessages(map[errorx.BizCode]string{...})
errorx.UnregisterErrorMessage(errorx.CodeInvalidParam)
errorx.ResetErrorMessages()
errorx.GetErrorMessage(errorx.CodeInvalidParam)
```

未注册时回退到内置文案；业务规则错误（4xxxx）无内置文案时按区间返回默认提示。

## 更新错误码的约定

新增或调整错误码时，请同步以下位置，避免映射漂移：

1. [code.go](code.go)：常量定义 + `HTTPStatus` 精确映射（如涉及特殊状态码）。
2. [message.go](message.go)：默认文案（若需要）。
3. 测试：`code_test.go` 的映射表与消息表断言。

> 别名（如 `CodeRecordNotFound`）不可在 `switch` 或注册表中与规范码重复出现，否则会导致编译失败。

## 测试与基准

```bash
go test -race -cover ./...
go test -run '^$' -bench . -benchmem ./...
```

## 许可证

[Apache License 2.0](../LICENSE)
