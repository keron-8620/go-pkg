# go-pkg

通用的 Go 语言公共库，以多模块仓库的形式组织，包含 `archive`、`cryptoutil`、`errorx` 等多个可独立引用的模块。

## 模块一览

| 模块 | 导入路径 | 说明 |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | 安全归档：zip 与 tar.gz 压缩/解压、单顶层目录校验、路径穿越与符号链接防护、原子落盘、条目数/大小/路径深度配额、包含/排除过滤器 |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | 加密与安全工具：AES-GCM、XChaCha20-Poly1305、Argon2id、bcrypt、scrypt、HKDF、HMAC、SHA-256/512、RSA/ECDSA 非对称加解密与签名、密钥生成、随机密码生成、流式文件加解密 |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | 结构化业务错误码与错误处理：错误码分段与 HTTP 状态映射、错误包裹与堆栈记录、数据库错误映射、Web 响应输出与 panic 兜底；详见 [errorx/README.md](errorx/README.md) |

## 目录结构

```
go-pkg/
├── archive/            # 安全归档模块
├── cryptoutil/         # 加密与安全工具模块
├── errorx/             # 业务错误码与错误处理模块
├── LICENSE             # Apache License 2.0
├── README.md
└── README.en.md
```

## 环境要求

- Go `1.27.4`（各模块 `go.mod` 均声明该版本；代码使用了 `errors.AsType` 等较新特性）。
- 静态检查工具需使用 Go 1.27 构建：`golangci-lint` 2.15.0 等以旧版本 Go 构建的二进制无法加载本仓库（会报 `package requires newer Go version`）。请使用与 Go 版本匹配的 lint 工具，或直接使用 `go vet`。

## 安装与引用

模块已声明完整导入路径 `github.com/keron-8620/go-pkg/<module>`，可单独 `go get`：

```bash
go get github.com/keron-8620/go-pkg/errorx@latest
go get github.com/keron-8620/go-pkg/cryptoutil@latest
go get github.com/keron-8620/go-pkg/archive@latest
```

在仓库内开发时，可直接进入各模块目录构建；如需跨模块引用，可将各模块加入 `go.work` 工作区：

```bash
git clone https://github.com/keron-8620/go-pkg.git
cd go-pkg/archive && go build ./...    # 每个模块目录下都有独立的 go.mod
```

> 各模块目录下的 `go.mod` 声明各自的导入路径；如需跨模块互相引用，可将相关模块加入 `go.work` 工作区。

## 快速开始

### errorx

```go
import (
	"github.com/keron-8620/go-pkg/errorx"
)

func loadUser(id string) error {
	if id == "" {
		return errorx.New(errorx.CodeMissingParam, "用户 ID 不能为空")
	}
	row, err := queryUser(id)
	if err != nil {
		// gorm.ErrRecordNotFound / 驱动文本等会被统一映射，无需逐层判断
		return errorx.FromDBError(err, "查询用户失败")
	}
	_ = row
	return nil
}

// Web 框架中输出统一响应体；5xx 会自动记录错误日志
func handle(c ResponseContext) {
	if err := loadUser("u-1"); err != nil {
		errorx.RespondWithError(c, err) // {"code":10404,"msg":"请求的资源不存在"}
	}
}
```

### archive

```go
import "github.com/keron-8620/go-pkg/archive"

err := archive.Zip("dist", "dist.zip")                              // 压缩目录为 zip
err = archive.TarGz("dist", "dist.tar.gz")                          // 压缩目录为 tar.gz
err = archive.Unzip("dist.zip", "out")                              // 解压；失败不会在目标留下半成品
top, err := archive.ValidateSingleDirZip("dist.zip")                // 校验归档只有一个顶层目录
```

行为与安全约束：

- 解压先把全部条目写入目标同级的临时目录，成功后再 rename 或合并到目标；源条目缺失、校验失败时目标目录保持不变。
- 拒绝绝对路径、`..` 路径段、Windows 盘符与 NUL 字节；父目录逐段 `Lstat`，最终文件以 `O_NOFOLLOW` 创建，避免目标目录中预置的符号链接把写入带出根目录（检查与打开之间仍有 TOCTOU 残余窗口，解压目标应只由可信进程写入）。
- 符号链接默认保留，并校验其指向在解压根目录内；可用 `WithSymlinks(archive.SymlinkSkip)` 跳过，或使用 `archive.SymlinkError` 直接报错。可安全还原的硬链接会被还原，FIFO、设备文件等条目返回 `ErrUnsupportedEntryType`。
- 默认限制：单文件 100 MiB、条目数 10000、解压总量 1 GiB、路径深度 100，可分别用 `WithMaxFileSize`、`WithMaxFiles`、`WithMaxTotalSize`、`WithMaxExtractPathDepth` 调整。
- `WithExcludePatterns`、`WithIncludeOnly`、`WithAllowedExtensions` 对压缩与解压两侧同时生效；模式不含 `/` 时匹配条目基名（basename），包含 `/` 时匹配完整相对路径。
- 默认归档文件权限 `0600`、解压文件 `0600`、目录 `0750`；`WithPreserveExecutable(true)` 可保留可执行位，`WithArchiveFileMode` / `WithExtractFileMode` / `WithExtractDirMode` 可覆盖默认权限。

### cryptoutil

```go
import "github.com/keron-8620/go-pkg/cryptoutil"

key, err := cryptoutil.GenerateRandomKeyWithSize(32)      // 32 字节随机密钥
if err != nil { ... }

encryptor, err := cryptoutil.NewFileEncryptor(key)        // AES-GCM 流式文件加解密
if err != nil { ... }
err = encryptor.EncryptFile(ctx, "plain.bin", "cipher.bin")

pwd, err := cryptoutil.GeneratePassword(16)               // 随机密码
```

行为与安全约束：

- 派生密钥长度限制在 16–1024 字节；scrypt 盐长度 8–1024 字节，N 必须是 2 的幂且内存占用不超过 128 MiB，越界参数返回 error 而不是 panic。
- `HMACHasher` 构造时复制 key，调用方可在创建后立即 `ZeroBytes` 原始 key；`AESFileEncryptor.Zero` 会同时使 V1/V2 两条加密路径失效。
- 流式解密要求最终认证块之后立即 EOF，任何尾部多余字节都会返回错误（`DecryptStream` / `DecryptFile`）。
- `ResolveKeyBytes` 仅将含 `-----BEGIN` 的输入视为内联 PEM，否则按文件路径读取（`Stat` 校验、上限 1 MiB、拒绝目录）；也可直接使用 `ResolveKeyFile`。
- RSA-OAEP 仅接受标准库 SHA-224 及以上哈希（SHA-256/384/512 及其截断变体），MD5/SHA-1 会被拒绝；使用 `EncryptOAEPWithHash` / `DecryptOAEPWithHash` 显式传入 `crypto.Hash`。
- 迁移提示：构造器签名的 `EncryptOAEP` / `DecryptOAEP`（接受 `func() hash.Hash`）已移除，请改用上述两个 `…WithHash` 函数；`EncryptOAEPString` / `DecryptOAEPString` 便捷函数保持不变。
- `VerifyString` 对无法识别的编码返回错误；纯十六进制且长度 ≥ 32 的输入按 hex 严格处理。

## 测试与质量检查

```bash
# 进入任一模块目录执行（以 archive 为例，其他模块同理）
cd archive
gofmt -l .
go vet ./...
go test -race ./...
go test -cover ./...   # 覆盖率
```

## 许可证

[Apache License 2.0](LICENSE)
