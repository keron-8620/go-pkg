# go-pkg

通用的 Go 语言公共库，以多模块仓库的形式组织，包含 `archive`、`cryptoutil`、`errorx`、`fileutils`、`serializer` 等可独立引用的模块。

## 模块一览

| 模块 | 导入路径 | 说明 |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | 安全归档：zip 与 tar.gz 压缩/解压、单顶层目录校验、路径穿越与符号链接防护、原子落盘、条目数/大小/路径深度配额、包含/排除过滤器 |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | 加密与安全工具：AES-GCM、XChaCha20-Poly1305、Argon2id、bcrypt、scrypt、HKDF、HMAC、SHA-256/512、RSA/ECDSA 非对称加解密与签名、密钥生成、随机密码生成、流式文件加解密 |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | 结构化业务错误码与错误处理：错误码分段与 HTTP 状态映射、错误包裹与堆栈记录、数据库错误映射、Web 响应输出与 panic 兜底；详见 [errorx/README.md](errorx/README.md) |
| `fileutils` | `github.com/keron-8620/go-pkg/fileutils` | 文件与目录工具：复制、移动、删除、创建目录、原子写入、私钥安全读写、路径校验与递归列举；详见 [fileutils/README.md](fileutils/README.md) |
| `serializer` | `github.com/keron-8620/go-pkg/serializer` | JSON/YAML 序列化与文件读写：函数式选项、原子写入、大小限制、协作式取消、符号链接与权限处理、统一 Result；详见 [serializer/README.md](serializer/README.md) |

## 目录结构

```
go-pkg/
├── archive/            # 安全归档模块
├── cryptoutil/         # 加密与安全工具模块
├── errorx/             # 业务错误码与错误处理模块
├── fileutils/          # 文件与目录工具模块
├── serializer/         # JSON/YAML 序列化与文件读写模块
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
go get github.com/keron-8620/go-pkg/fileutils@latest
go get github.com/keron-8620/go-pkg/serializer@latest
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
err = archive.Unzip("dist.zip", "out")                              // 解压；目标已存在时失败会回滚
top, err := archive.ValidateSingleDirZip("dist.zip")                // 校验归档只有一个顶层目录
```

行为与安全约束：

- 解压先把全部条目写入目标同级的临时目录；目标不存在时直接 rename，目标已存在时先备份旧目录，提交成功后再把旧目录中未被归档覆盖的条目合并回来。任何一步失败都会回滚，目标目录保持原样。
- 提交时归档内容优先：归档中的目录会替换目标里的同名普通文件；只有目标中已有目录与归档中同名普通文件冲突时才返回 `ErrDestinationConflict`。回滚只覆盖进程内的错误，崩溃、断电以及 Windows 上“先删除再改名”的替换窗口不在原子性保证内（不做 fsync）。
- 拒绝绝对路径、任何 `..` 路径段（包括 `a/../b` 这种清理后仍在根内的写法）、Windows 盘符与 NUL 字节；Windows 上还拒绝内嵌冒号（NTFS 备用数据流）、尾随点/空格和设备名（CON、NUL、COM1 等）。父目录逐段 `Lstat`，最终文件以 `O_NOFOLLOW` 创建，避免目标目录中预置的符号链接把写入带出根目录（检查与打开之间仍有 TOCTOU 残余窗口，解压目标应只由可信进程写入）。
- 符号链接默认保留，并校验其指向在解压根目录内；可用 `WithSymlinks(archive.SymlinkSkip)` 跳过，或使用 `archive.SymlinkError` 直接报错；压缩时可用 `WithRejectEscapingSymlinks(true)` 拒绝指向归档外部的链接。硬链接在全部条目处理完之后解析，因此支持链接先于目标出现的 tar 归档；目标条目缺失或被过滤器跳过时返回 `ErrMissingHardlinkTarget`，整个解压失败。FIFO、设备文件等条目返回 `ErrUnsupportedEntryType`。
- 默认限制：单文件 100 MiB、条目数 10000（目录与链接也计入）、解压总量 1 GiB、路径深度 100；结构校验同样受条目数、单文件大小、总量与 Context 约束；字段为 0 表示不限制，可用 `WithOptions` 在 `DefaultOptions()` 基础上统一修改，也可分别用 `WithMaxFileSize`、`WithMaxFiles`、`WithMaxTotalSize`、`WithMaxExtractPathDepth` 调整。
- tar 结束标记之后只允许 1 MiB 以内的填充，追加的 gzip member 会被忽略；zip 的中央目录会在检查配额前整体解析，超大 zip 仍可能占用较多内存。
- 出于安全考虑，解压不还原归档中的属主、时间戳与 setuid/setgid 位，只保留普通权限位。
- `WithExcludePatterns`、`WithIncludeOnly`、`WithAllowedExtensions` 对压缩与解压两侧同时生效；模式不含 `/` 时匹配条目基名（basename），包含 `/` 时匹配完整相对路径。
- 默认归档文件权限 `0600`、解压文件 `0600`、目录 `0750`；`WithPreserveExecutable(true)` 可保留可执行位，`WithArchiveFileMode` / `WithExtractFileMode` / `WithExtractDirMode` 可覆盖默认权限。

### fileutils

```go
import (
	"context"

	"github.com/keron-8620/go-pkg/fileutils"
)

ctx := context.Background()
err := fileutils.CopyFile(ctx, "src.bin", "dst.bin") // 同目录临时文件 + rename 原子替换
err = fileutils.Move(ctx, "old.bin", "new.bin")      // 跨文件系统时降级为复制 + 删除
err = fileutils.SafeRemoveAll(ctx, "tmp")            // 支持上下文取消
err = fileutils.MkdirAll(ctx, "data/cache", 0o755)   // 递归创建目录
```

行为与安全约束：

- 平台支持：Linux、macOS 与类 BSD 系统；Windows、plan9 等非 Unix 平台不提供实现，无法编译本包。
- `CopyFile` / `WriteReaderToFile` 使用同目录临时文件 + `rename` 原子替换，保留源文件权限与 mtime；`WriteReaderToFile(..., overwrite=false)` 通过硬链接保证不覆盖并发创建的文件。
- `CopyDir` / `SyncNewFiles` 只保留文件内容、权限位与 mtime；属主/属组、ACL、xattr、setuid/setgid 位、硬链接关系与稀疏文件不会保留。
- `Move` 只在真正的跨文件系统错误时降级为复制 + 删除，临时路径唯一；若目标已写入但删除源失败，会返回说明“目标已写入”的错误。
- `CopyDir` 拒绝源目录本身是符号链接；树内符号链接按链接本身复制。目标位于源内部时返回 `ErrDestinationInsideSource`。
- 私钥读写拒绝符号链接、检查属主/权限并原子替换；只收紧本次新建的目录。
- `ValidatePath` 只拒绝真正的相对逃逸（清理后为 `..` 或以 `../` 开头），`a/../b` 合法。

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

### serializer

```go
import "github.com/keron-8620/go-pkg/serializer"

result, err := serializer.WriteJSON("config.json", cfg,
	serializer.WithAtomic(true),
	serializer.WithIndent(2),
)
if err != nil {
	log.Fatal(err)
}
_ = result // {FilePath, Size, Duration, Success, Error}；失败时也非 nil

var loaded map[string]any
if _, err := serializer.ReadJSON("config.json", &loaded, serializer.WithMaxFileSize(1<<20)); err != nil {
	if errors.Is(err, fs.ErrNotExist) {
		// 错误链保留 fs.ErrNotExist / fs.ErrPermission / context.Canceled
	}
}

yamlBytes, _, err := serializer.MarshalYAML(map[string]any{"name": "demo"})
_ = yamlBytes
_ = err
```

行为与安全约束：

- `WithAtomic(true)` 使用目标目录内唯一临时文件 + `fsync` + `rename`，失败自动清理；并发写同一路径不会因共享临时文件名互相破坏，覆盖已有文件时保留权限位。
- 写入先完整编码到内存并检查 `WithMaxFileSize`，再打开目标文件；编码失败或超限不会截断原文件。非原子写入在磁盘失败时仍可能留下部分内容。
- 读取先 `Stat`，再用 `io.LimitReader` 限制实际读取量，降低 TOCTOU；空文件/纯空白返回错误。
- 目标为符号链接时原子与非原子写入都跟随到最终目标，链接本身保持不变；悬空链接报错。
- 路径允许相对/绝对路径，仅拒绝空路径、纯空白和 NUL；本包不做沙箱或目录穿越防护，不可信路径需调用方自行校验。
- `WithTimeout(0)` 为默认（不设置额外超时）；`WithContext` 取消是协作式的，文件 I/O 在每次读写前检查。
- 默认 `FileMode=0644`、`DirMode=0755`、`Indent=0`、`Atomic=false`、`MaxFileSize=0`、`EscapeHTML=true`；`DefaultOptions()` 返回可安全修改的副本，可配合 `WithOptions` 一次性传入整组配置。
- `Result.Duration` 在 JSON 中是纳秒整数，在 YAML 中是 goccy 编码的可读字符串（如 `1ms`）。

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
