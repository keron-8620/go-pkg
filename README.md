# go-pkg

通用的 Go 语言公共库，以多模块仓库的形式组织，包含 `archive`、`cryptoutil`、`db`、`errorx`、`fileutils`、`remote`、`serializer` 等可独立引用的模块。

## 模块一览

| 模块 | 导入路径 | 说明 |
| --- | --- | --- |
| `archive` | `github.com/keron-8620/go-pkg/archive` | 安全归档：zip 与 tar.gz 压缩/解压、单顶层目录校验、路径穿越与符号链接防护、原子落盘、条目数/大小/路径深度配额、包含/排除过滤器 |
| `cryptoutil` | `github.com/keron-8620/go-pkg/cryptoutil` | 加密与安全工具：AES-GCM、XChaCha20-Poly1305、Argon2id、bcrypt、scrypt、HKDF、HMAC、SHA-256/512、RSA/ECDSA 非对称加解密与签名、密钥生成、随机密码生成、流式文件加解密 |
| `db` | `github.com/keron-8620/go-pkg/db` | 数据库访问辅助：基于 `sqlx`（`database/sql`）的连接池创建、超时/慢查询/日志包装、数据库错误映射（含常见驱动/ORM 文案识别）与列表分页/过滤/排序输入校验；详见 [db/README.md](db/README.md) |
| `errorx` | `github.com/keron-8620/go-pkg/errorx` | 结构化业务错误码与错误处理：错误码分段与 HTTP 状态映射、错误包裹与堆栈记录、Web 响应输出与 panic 兜底；详见 [errorx/README.md](errorx/README.md) |
| `fileutils` | `github.com/keron-8620/go-pkg/fileutils` | 文件与目录工具：复制、移动、删除、创建目录、原子写入、私钥安全读写、路径校验与递归列举；详见 [fileutils/README.md](fileutils/README.md) |
| `remote` | `github.com/keron-8620/go-pkg/remote` | SSH/WinRM 传输层：凭据解析、主机密钥校验、单命令执行、WinRM 客户端构造；详见 [remote/README.md](remote/README.md) |
| `serializer` | `github.com/keron-8620/go-pkg/serializer` | JSON/YAML 序列化与文件读写：函数式选项、原子写入、大小限制、协作式取消、符号链接与权限处理；详见 [serializer/README.md](serializer/README.md) |

## 目录结构

```
go-pkg/
├── archive/            # 安全归档模块
├── cryptoutil/         # 加密与安全工具模块
├── db/                 # 数据库访问、操作包装与错误映射模块
├── errorx/             # 业务错误码与错误处理模块
├── fileutils/          # 文件与目录工具模块
├── remote/             # SSH/WinRM 传输层模块
├── serializer/         # JSON/YAML 序列化与文件读写模块
├── LICENSE             # Apache License 2.0
├── README.md
└── README.en.md
```

## 环境要求

- Go `1.24.0` 及以上：`errorx` 与 `serializer` 声明 `go 1.24.0`（`errorx` 的基准测试使用 `testing.B.Loop`，`serializer` 使用 `testing.B.Loop` 等 1.24 特性）；`cryptoutil` 声明 `go 1.26.0`（受 x/crypto 要求）；`archive` 与 `fileutils` 声明 `go 1.27.0`，`db` 与 `remote` 声明 `go 1.27.4`；`remote` 在 Unix 与 Windows 上构建，其他平台的私钥读取/SSH agent 返回不支持错误。
- 静态检查工具需使用 Go 1.27 构建：`golangci-lint` 2.15.0 等以旧版本 Go 构建的二进制无法加载本仓库（会报 `package requires newer Go version`）。请使用与 Go 版本匹配的 lint 工具，或直接使用 `go vet`。

## 安装与引用

模块已声明完整导入路径 `github.com/keron-8620/go-pkg/<module>`。发布状态见 [RELEASING.md](RELEASING.md)：`cryptoutil v0.1.0`、`fileutils v0.1.0` 已推送 tag，可通过 `go get` 引用；`errorx v0.5.0` 待推送 tag；`archive`、`db`、`remote`、`serializer` 尚未发布，`cryptoutil` 的 `v0.1.1`/`v0.1.2` tag 也尚未同步到远端。尚未发布的模块请先在 `go.mod` 中用 `replace` 指向本仓库的本地 clone（或把各模块加入 `go.work`）。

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
	"github.com/keron-8620/go-pkg/db"
	"github.com/keron-8620/go-pkg/errorx"
)

var reg = errorx.NewRegistry(errorx.Options{})

func loadUser(id string) error {
	if id == "" {
		return reg.New(errorx.CodeMissingParam, "用户 ID 不能为空")
	}
	row, err := queryUser(id)
	if err != nil {
		// sql.ErrNoRows / 驱动文本等会被统一映射，无需逐层判断
		return db.MapError(err)
	}
	_ = row
	return nil
}

// Web 框架中输出统一响应体；5xx 会自动记录错误日志
func handle(c ResponseContext) {
	if err := loadUser("u-1"); err != nil {
		reg.RespondWithError(c, err) // {"code":1000041,"msg":"请求的资源不存在"}
	}
}
```

### archive

```go
import "github.com/keron-8620/go-pkg/archive"

err := archive.Zip("dist", "dist.zip")                              // 压缩目录为 zip
err = archive.TarGz("dist", "dist.tar.gz")                          // 压缩目录为 tar.gz
err = archive.Unzip("dist.zip", "out")                              // 解压；目标已存在时正常失败会回滚
top, err := archive.ValidateSingleDirZip("dist.zip")                // 校验归档只有一个顶层目录
```

行为与安全约束：

- 解压先把全部条目写入目标同级的临时目录；目标不存在时直接 rename，目标已存在时先备份旧目录，提交成功后再把旧目录中未被归档覆盖的条目合并回来。正常失败路径会回滚到原始目标；若回滚本身失败，旧内容保留在备份目录中，目标可能已部分合并，错误中会给出备份路径。
- 提交时归档内容优先：归档中的目录会替换目标里的同名普通文件；只有目标中已有目录与归档中同名非目录条目（普通文件、符号链接或硬链接）冲突时才返回 `ErrDestinationConflict`。回滚只覆盖进程内的错误，崩溃、断电不在原子性保证内（不做 fsync）。提交后备份目录的清理是尽力而为的，失败时可能遗留 `.archive-backup-*`；合并阶段回滚本身失败时会保留备份目录并在错误中给出路径。
- 拒绝绝对路径、任何 `..` 路径段（包括 `a/../b` 这种清理后仍在根内的写法）、Windows 盘符与 NUL 字节；解析到归档根的非目录条目（如名为 `.` 的普通文件）返回 `ErrInvalidPath`，tar 的根目录条目会被跳过。父目录逐段 `Lstat`，最终文件以 `O_NOFOLLOW` 创建，避免目标目录中预置的符号链接把写入带出根目录（检查与打开之间仍有 TOCTOU 残余窗口，解压目标应只由可信进程写入）。
- 不同原始名归一化后落入同一路径（反斜杠/斜杠混用、`./a` 与 `a` 等）会在解压与 `ValidateSingleDir` 校验时返回 `ErrDestinationConflict`；原始名相同的重复条目按归档顺序覆盖，与 tar 语义一致。
- 符号链接默认保留，并校验其指向在解压根目录内（目标中的反斜杠按分隔符校验，创建时也统一转成分隔符）；可用 `WithSymlinks(archive.SymlinkSkip)` 跳过，或使用 `archive.SymlinkError` 直接报错；压缩时可用 `WithRejectEscapingSymlinks(true)` 拒绝指向归档外部的链接。硬链接在目标已存在时立即建立（之后覆盖目标不会影响已建立的链接），目标尚未出现时延后解析，因此支持链接先于目标出现的 tar 归档；目标条目缺失或被过滤器跳过时返回 `ErrMissingHardlinkTarget`，整个解压失败；目标存在但不是普通文件（目录、符号链接等）时返回 `ErrUnsupportedEntryType`。FIFO、设备文件等条目同样返回 `ErrUnsupportedEntryType`。
- 默认限制：单文件 100 MiB、条目数 10000（目录、链接、tar 根目录与 pax 全局头也计入）、解压总量 1 GiB（压缩时先按 stat 大小预检、再按实际写入的常规文件字节复核，超出返回 `ErrTotalSizeExceeded`）、路径深度 100；结构校验同样受条目数、单文件大小、总量与 Context 约束；解压时大小配额按会被读取的常规条目声明大小累计——zip 中被过滤器跳过的条目不会被解压，因此不计入；tar.gz 中被跳过的条目仍会被读取，必须计入，否则过滤器会成为绕过大小限制的通道（结构校验读取全部条目，统计所有常规条目）；此外解压会在写入过程中按实际字节约束总量，防止伪造声明尺寸在触发大小校验前写满磁盘；字段为 0 表示不限制，可用 `WithOptions` 在 `DefaultOptions()` 基础上统一修改（三个 mode 字段的零值会自动补成默认值），也可分别用 `WithMaxFileSize`、`WithMaxFiles`、`WithMaxTotalSize`、`WithMaxExtractPathDepth` 调整。
- 崩溃、强制终止或回滚失败可能留下 `.extract-*`、`.archive-backup-*` 暂存目录；本包创建时会写入同名 `.marker` 标记文件。`archive.StagingDirs(dir)` 只返回带标记的目录，并用 `SafeToDelete` 给出“是否可安全删除”判断：解压暂存目录为 `true`（只含失败/中断解压的部分产物），提交备份目录为 `false`（可能保存目标目录的唯一旧副本）。`SafeToDelete` 只表示删除不会丢失用户数据，并不表示目录当前未被使用：活动解压目录同样是 `true`，清理应使用 `CleanupStaging` 而不是直接删除。`archive.CleanupStaging(dir)` 只删除判定为安全的目录，备份目录会保留，需人工确认后处理；用户自建的同前缀目录不会被误判。标记通过 O_NOFOLLOW 打开并校验大小，解压期间对标记持有排他锁，`CleanupStaging` 会跳过正在使用的暂存目录：Linux、macOS、类 BSD 使用 flock，Windows 使用 LockFileEx，Solaris/AIX 使用 POSIX 记录锁，同进程并发由进程内登记表补充检测；没有文件锁的平台（plan9、js/wasm 等）使用 mtime 租约：解压期间每 2s 刷新标记 mtime（可用 `WithStagingLeaseHeartbeat` 调整），`CleanupStaging` 只删除静默超过 15s 宽限期（可用 `CleanupStagingWithGrace` 调整）的目录，宽限期应显著大于心跳间隔；仅当锁能力存在但文件系统拒绝加锁（如部分 NFS/FUSE）时，`CleanupStaging` 才会返回 `ErrStagingCleanupUnsupported` 并拒绝删除，避免误删并发解压目录；确认没有并发压缩/解压进程时，可改用 `CleanupStagingUnsafe` 强制清理（解压本身在锁不可用时降级为无锁继续工作）；清理时会顺带删除没有对应目录（或原路径已被符号链接/普通文件取代）的孤儿标记，同一暂存单元只计一次，单个目录失败不会阻止其余目录；旧版本留下的无标记暂存目录不会被识别，需手工清理。
- 压缩源支持目录、文件与当前目录 `.`（顶层名取解析后的目录名），无法推导顶层名的源（如 `/`）返回 `ErrInvalidPath`；条目名含反斜杠时默认返回 `ErrInvalidPath`；显式传入 `WithAllowBackslashNames(true)` 可放行（解压端仍会把反斜杠归一化为分隔符，名字可能改变，只建议在归档交给外部工具消费时使用；不同原始名归一化后落入同一路径会返回 `ErrDestinationConflict`，不会静默覆盖，同名条目仍按归档顺序覆盖）。替换已存在的归档时先把旧档 rename 成同级备份再 rename 新档，失败会回滚，不会先删除旧档；备份删除失败时返回 `ErrBackupLeftover`（新档已提交成功，旧数据可能残留在错误给出的路径）。解压源必须是常规文件；Unix 上以 O_NONBLOCK 打开后再用 fstat 检查，目录、FIFO 等返回 `ErrInvalidPath`，即使源在检查后被替换成 FIFO 也不会阻塞。
- tar 结束标记之后只允许 1 MiB 以内的填充，追加的 gzip member 会被忽略；zip 解压会先从尾部目录（EOCD）预检声明的条目数，超过 `MaxFiles` 直接拒绝，避免标准库在配额生效前为巨型中央目录分配内存；声明值不可靠时仍由标准库解析后再兜底检查，超大 zip 仍可能占用较多内存。
- 解压去重按条目名的字节比较：在大小写不敏感或 Unicode 归一化的文件系统（如 macOS 默认 APFS）上，仅大小写/规范化形式不同的条目仍可能落到同一路径并互相覆盖。
- 无文件锁平台的租约依赖标记 mtime 与本机时钟；跨主机共享文件系统且时钟偏差较大时清理判定可能不准，应保持时钟同步；活动解压若被长时间暂停（超过宽限期），仍可能被并发清理误删。
- 出于安全考虑，解压不还原归档中的属主、时间戳与 setuid/setgid 位，只保留普通权限位。
- `Unzip` / `Untar*` 拒绝“是当前工作目录或包含当前工作目录”的目标；提交阶段的 rename 会换走 cwd，导致后续相对路径失效。需要解压到当前目录时请先 `chdir` 到目标父目录再传入绝对路径。
- 平台支持：Linux、macOS 与类 BSD 系统；Windows 为实验性支持（CI 会运行 windows/amd64 测试），Solaris/AIX 可编译并使用 fcntl 锁。
- `WithExcludePatterns`、`WithIncludeOnly`、`WithAllowedExtensions` 对压缩与解压两侧同时生效；模式不含 `/` 时匹配条目基名（basename），包含 `/` 时匹配完整相对路径。
- 默认租约心跳 2s（`WithStagingLeaseHeartbeat` 可调，0 取默认值）；默认归档文件权限 `0600`、解压文件 `0600`、目录 `0750`；`WithPreserveExecutable(true)` 可保留可执行位，`WithArchiveFileMode` / `WithExtractFileMode` / `WithExtractDirMode` 可覆盖默认权限。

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
err = fileutils.MkdirAll("data/cache", 0o755)         // 递归创建目录
```

行为与安全约束：

- 平台支持：Linux、macOS 与类 BSD 系统；Windows、plan9 等非 Unix 平台不提供实现，无法编译本包。
- `CopyFile` / `WriteReaderToFile` 使用同目录临时文件 + `rename` 原子替换，保留源文件权限与 mtime；`WriteReaderToFile(..., overwrite=false)` 通过硬链接保证不覆盖并发创建的文件。
- `CopyDir` / `SyncNewFiles` 只保留文件内容、权限位与 mtime；属主/属组、ACL、xattr、setuid/setgid 位、硬链接关系与稀疏文件不会保留。
- `Move` 只在真正的跨文件系统错误时降级为复制 + 删除，临时路径唯一；若目标已写入但删除源失败，会返回说明“目标已写入”的错误。
- `CopyDir` 拒绝源目录本身是符号链接；树内符号链接按链接本身复制。目标位于源内部时返回 `ErrDestinationInsideSource`。
- 私钥读写拒绝符号链接、检查属主/权限并原子替换；只收紧本次新建的目录。
- `ValidatePath` 只拒绝真正的相对逃逸（清理后为 `..` 或以 `../` 开头），`a/../b` 合法。
- `SafeRemoveAllWithOptions` 的 `AdditionalProtected` 同时保护路径本身、其子路径与**祖先目录**：删除祖先会连带删除受保护树，因此一并拒绝。
- 复制大文件时临时文件在写入期间保持 `0600`，复制完成后才应用源权限，避免崩溃时留下宽权限的半写文件。

### cryptoutil

```go
import "github.com/keron-8620/go-pkg/cryptoutil"

key, err := cryptoutil.GenerateRandomKeyWithSize(32)      // 32 字节随机密钥
if err != nil { ... }

encryptor, err := cryptoutil.NewAESFileEncryptor(key)        // AES-GCM 流式文件加解密
if err != nil { ... }
err = encryptor.EncryptFile(ctx, "plain.bin", "cipher.bin")

pwd, err := cryptoutil.GeneratePassword(16)               // 随机密码
```

行为与安全约束：

- 派生密钥长度限制在 16–1024 字节；scrypt 盐长度 8–1024 字节，N 必须是 2 的幂且内存占用不超过 128 MiB，越界参数返回 error 而不是 panic。
- `HMACHasher` 构造时复制 key，调用方可在创建后立即 `ZeroBytes` 原始 key；文件格式为单版本 v1（50 字节头 + 16 字节 key ID），`AESFileEncryptor.Zero` 会使后续流式加解密失效；格式细节见 `cryptoutil/FORMAT.md`。
- 流式解密要求最终认证块之后立即 EOF，任何尾部多余字节都会返回错误（`DecryptStream` / `DecryptFile`）。
- `ResolveKeyBytes` 仅将含 `-----BEGIN` 的输入视为内联 PEM，否则按文件路径读取（`Stat` 校验、上限 1 MiB、拒绝目录）；也可直接使用 `ResolveKeyFile`。
- RSA-OAEP 仅接受标准库 SHA-224 及以上哈希（SHA-256/384/512 及其截断变体），MD5/SHA-1 会被拒绝；使用 `EncryptOAEPWithHash` / `DecryptOAEPWithHash` 显式传入 `crypto.Hash`。
- 迁移提示：构造器签名的 `EncryptOAEP` / `DecryptOAEP`（接受 `func() hash.Hash`）已移除，请改用上述两个 `…WithHash` 函数；`EncryptOAEPString` / `DecryptOAEPString` 便捷函数保持不变。
- 包级 `VerifyStringAuto` 自动识别 PHC、hex、base64 编码：无法识别的编码返回 error，可解码但摘要长度与 hasher 输出不匹配时返回 `(false, nil)`。password hasher 的 `HashString`/`VerifyString` 处理 PHC/bcrypt 字符串；HMAC/SHA 等原始哈希使用 `HashHex`/`HashBase64` 与 `VerifyHex`/`VerifyBase64`。

### serializer

```go
import "github.com/keron-8620/go-pkg/serializer"

n, err := serializer.WriteJSON("config.json", cfg,
	serializer.WithAtomic(true),
	serializer.WithIndent(2),
)
if err != nil {
	log.Fatal(err)
}
_ = n // 实际写入的字节数

var loaded map[string]any
if _, err := serializer.ReadJSON("config.json", &loaded, serializer.WithMaxFileSize(1<<20)); err != nil {
	if errors.Is(err, fs.ErrNotExist) {
		// 错误链保留 fs.ErrNotExist / fs.ErrPermission / context.Canceled
	}
}

yamlBytes, err := serializer.MarshalYAML(map[string]any{"name": "demo"})
_ = yamlBytes
_ = err
```

行为与安全约束：

- `WithAtomic(true)` 使用目标目录内唯一临时文件 + `fsync` + `rename`，失败自动清理；并发写同一路径不会因共享临时文件名互相破坏，覆盖已有文件时保留普通权限位（不保留 setuid/setgid/sticky）。临时文件写入完成前保持 `0600`；rename 后同步父目录，同步失败返回错误；rename 会创建新 inode：属主和组会变为当前进程用户/组，ACL/xattr 不保留，已有硬链接仍指向旧 inode；写入只需父目录权限，目标文件只读也能被替换；原子新文件不受 umask 影响。
- 非原子写入（默认）先完整编码到内存并检查 `WithMaxFileSize`；目标已存在时以 `O_WRONLY` 打开（不截断），明确不存在时才以 `O_CREATE|O_EXCL` 创建。复查 context 并确认普通文件后写入，成功写完才截断到实际长度；编码失败或超限不会截断原文件，首块写入前取消不会改动原文件，若目标原本不存在会尽力删除本次创建的空文件，开始写入后取消或失败时会尽量截断到实际写入长度以避免旧尾部残留，但截断本身失败时仍可能留下新旧混合内容。
- 读取和写入都先 `Stat`；读取再用 `io.LimitReader` 限制实际读取量，降低 TOCTOU。空文件/纯空白返回错误，目录、FIFO、设备文件会被拒绝（`ErrNonRegularFile`）。Unix 下读取与非原子写都以 `O_NONBLOCK` 打开（原子写只创建临时文件），即使路径在 `Stat` 与 `Open` 之间被替换为 FIFO 也不会阻塞，打开后还会复核；非 Unix 平台仍存在极小的替换窗口。文件不存在时错误链保留原始 `*fs.PathError`。
- 业务错误提供哨兵：`ErrEmptyFile`、`ErrEmptyData`、`ErrFileTooLarge`、`ErrInvalidPath`、`ErrInvalidReceiver`、`ErrNonRegularFile`、`ErrMultipleDocuments`，可用 `errors.Is` 分类。
- 目标为符号链接时原子与非原子写入都跟随到最终目标，链接本身保持不变；悬空链接报错。
- 路径允许相对/绝对路径，仅拒绝空路径、纯空白和 NUL；本包不做沙箱或目录穿越防护，不可信路径需调用方自行校验。
- `WithTimeout(0)` 以及 `Read/Write*WithTimeout` 的 `timeout<=0` 都表示不设置额外超时；`WithContext` 取消是协作式的，文件 I/O 在关键边界检查，读取在解码后、非原子写截断后关闭前、原子写 rename 前还会再检查一次。超过 deadline 的调用会尽量返回超时，但检查点之后（rename/sync/close 期间）到期仍可能成功。
- YAML 文件/输入必须是单个文档：多个非空数据文档返回 `ErrMultipleDocuments`，尾随空文档按单文档处理；仅注释、仅 `---` 或仅 `...` 返回 `ErrEmptyFile`/`ErrEmptyData`；实现只解析一次 AST 并复用节点解码，避免重复解析。JSON 把 `null` 解码到 map/slice 时置 nil 并成功，YAML 把 `null` 解码到 mapping 目标会报错；YAML 锚点/别名展开规模不受本包限制，不受信 YAML 需调用方限制输入。
- 默认 `FileMode=0644`、`DirMode=0755`、`Indent=0`、`Atomic=false`、`MaxFileSize=0`、`EscapeHTML=true`；`DefaultOptions()` 返回可安全修改的副本，可配合 `WithOptions` 一次性传入整组配置；`WithOptions` 会把 0 值 `FileMode`/`DirMode` 归一化为默认值、nil `Context` 归一化为 `context.Background()`。

## 并发语义

- `errorx.Registry` 的配置读写由 RWMutex 保护，可并发创建错误；配置修改建议在启动阶段完成（一次错误创建可能读到配置的不同版本）。
- `serializer` 的原子写并发同一路径时最后一个 `rename` 获胜，每次内容完整；非原子写不保证并发安全，调用方需自行串行化。
- `archive` 同一目标目录的并发解压使用唯一暂存目录，但提交阶段会替换目标目录，调用方应避免对同一目标并发解压。
- `cryptoutil.AESFileEncryptor` 的文件加解密可并发调用（内部 RWMutex）；password hasher 无状态可并发；`Zero` 之后实例不可再用。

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
