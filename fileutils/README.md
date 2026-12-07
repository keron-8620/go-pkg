# fileutils

通用文件与目录工具包（仅支持类 Unix 系统），模块路径：

```text
github.com/keron-8620/go-pkg/fileutils
```

包名为 `fileutils`，可直接导入：

```go
import "github.com/keron-8620/go-pkg/fileutils"
```

## 平台支持

本包使用 `//go:build unix` 构建标签，仅支持 Linux、macOS、FreeBSD、OpenBSD、
NetBSD 等类 Unix 系统。Windows、plan9、js/wasm 等非 Unix 平台不提供实现，
无法正常构建和使用；其中 `go build .` 会报 “build constraints exclude all Go
files”，而 `go build ./...` 可能静默跳过该包。这是有意为之：路径语义、权限位与
私钥检查都依赖 POSIX 语义。

## 能力概览

| 函数/类型 | 说明 |
| --- | --- |
| `CopyFile(ctx, src, dst)` / `CopyFileWithOptions(ctx, src, dst, opts)` | 复制单个文件；同目录临时文件 + `rename` 原子替换，保留源权限与 mtime；`dst` 是目录时自动拼接文件名；目标为符号链接时替换链接本身；解析后与源指向同一路径时直接 no-op。`opts.NoSync=true` 跳过 `fsync` 换吞吐（崩溃可能丢数据）；属主/xattr/setuid/硬链接/稀疏见下方 CopyOptions 表 |
| `CopyDir(ctx, src, dst, copyContents)` / `CopyDirWithOptions(...)` | 复制目录树；源目录本身不能是符号链接，树内符号链接按链接本身复制；文件/目录同名类型冲突返回 `ErrTypeConflict`（同时满足 `ErrPathExist`）而不是嵌套；解析后与源指向同一路径时 no-op（包括 `dst` 是指向 `src` 的符号链接；此时返回成功但不复制，若需按独立目录处理请先 `EvalSymlinks`）；目录层级上限 100（含起始目录）；CopyOptions 的保留项对整棵树生效 |
| `SyncNewFiles(ctx, src, dst, copyContents)` / `SyncNewFilesWithOptions(...)` | 只复制目标中不存在的条目，已存在则跳过（类型冲突不覆盖，计入返回的 `SyncStats.Conflicts`）；并发创建同名文件也不会覆盖；失败时删除本次新建的目标，目录层级上限 100（含起始目录）。返回 `(SyncStats, error)`，汇报新建文件/链接数 `Copied`、跳过数 `Skipped`、冲突路径 `Conflicts` 与新建目录数 `Dirs` |
| `Move(ctx, src, dst)` / `MoveWithOptions(ctx, src, dst, opts)` | 重命名；仅在真正的跨文件系统错误（`EXDEV`）时降级为复制 + 删除源；源是符号链接且解析后指向目标路径（含目标父目录是符号链接、最终落在同一文件）时拒绝移动；目标符号链接解析后与源指向同一文件时同样拒绝（`ErrDestinationInsideSource`），避免跨设备降级删除源后留下悬空链接；`opts.NoSync=true` 跳过跨文件系统降级路径的 fsync；`opts.PreserveOwner` / `PreserveModeBits` / `PreserveXattrs` / `PreserveHardlinks` / `Sparse` 在跨设备降级时同样生效 |
| `Remove(path)` | 删除文件或空目录；路径不存在返回 nil；悬空符号链接会被删除 |
| `RemoveAll(ctx, path)` / `SafeRemoveAll(ctx, path)` / `SafeRemoveAllWithOptions(ctx, path, opts)` | 递归删除；支持上下文取消；`SafeRemoveAll` 额外拒绝系统目录、挂载点（Linux）以及包含挂载点的目录（防止递归进入挂载卷后清空内容）、当前工作目录及其父目录；`SafeRemoveAllWithOptions` 可追加 `AdditionalProtected` 保护路径（会解析符号链接），或用 `AllowSystemSubdirs` 放行受保护目录的子项（如 `/home/user/tmp`） |
| `RemoveEmptyDir(path)` | 仅删除空目录；路径不存在返回 nil |
| `Mkdir(path, perm)` / `MkdirAll(path, perm)` | 创建单层/多层目录；已存在但非目录返回 `ErrPathExist`；两者都不跟随最终路径的符号链接（链接即使指向目录也返回 `ErrPathExist`） |
| `EnsureParentDir(dstPath)` | 递归创建目标路径的所有父目录，权限 0755（受进程 umask 影响）；采用 `os.MkdirAll` 语义，会跟随父路径中的符号链接 |
| `WriteReaderToFile(ctx, r, path, mode, overwrite)` | 原子写入；`overwrite=false` 通过硬链接保证不覆盖并发创建的文件，无硬链接文件系统退化为 `O_EXCL` 复制并恢复 mtime；覆盖已存在的普通文件时取原权限位与 `mode` 的交集（`mode=0` 时保留原权限，不会悄然放宽，允许显式收紧），新建文件使用 `mode`，父目录按 0755 创建；目标已存在时错误同时满足 `os.ErrExist` 与 `ErrPathExist`；`overwrite=true` 且目标是目录时返回 `ErrPathExist` |
| `ReadPrivateKeyFile(path)` | 私钥安全读取：拒绝符号链接、检查属主与权限、限制大小、`O_NOFOLLOW` 打开并校验 inode 未被替换 |
| `WritePrivateKeyFile(path, data)` | 私钥原子写入（0600）；拒绝符号链接目录；父路径中的符号链接会被解析，写入落在真实目录；只收紧本次新建的父目录到 0700，已存在目录保持原权限 |
| `ListFileInfo(ctx, path)` | 递归列举文件信息（含 mode、符号链接标记，深度上限 100；不跟随符号链接）；快速操作不接收 ctx，该函数因递归遍历保留 ctx |
| `GetFileInfo(path)` | 获取单个路径的 `os.FileInfo`（使用 `Lstat`，不跟随末尾符号链接） |
| `ValidatePath(path)` | 校验路径非空、不含 NUL、不包含真正的相对逃逸（清理后为 `..` 或以 `../` 开头） |
| `ErrPathExist` / `ErrDestinationInsideSource` / `ErrIsDirectory` / `ErrNotRegular` / `ErrSymlink` / `ErrTypeConflict` / `ErrDirectoryNotEmpty` / `ErrProtectedPath` / `ErrPartialMove` | 可用 `errors.Is` 判定的哨兵错误（见下文“错误与部分成功语义”） |

## 目录复制语义

`CopyDir` / `SyncNewFiles` 的 `copyContents` 参数与 `cp -r` 对齐：

- `copyContents=true`：把 `src` 内的内容复制到 `dst`，类似 `cp -r src/. dst`；
- `copyContents=false`：`dst` 不存在时复制为 `dst`；`dst` 是已存在目录时复制为 `dst/<src 目录名>`。

目标位于源路径内部时返回 `ErrDestinationInsideSource`，不会递归复制自身。

目标位置本身是符号链接时：`CopyFile`、`WriteReaderToFile` 与 `Move` 替换链接
本身，`CopyDir` 返回 `ErrSymlink`，均不跟随链接写入链接指向的目录（与
`cp`/`mv` 的默认行为不同）。
只有本次新建的目标目录才会恢复 mode、mtime 与可选属主；已存在目标目录的
元数据保持不变。

默认只保证文件内容、权限位（mode）与 mtime 一致；属主/属组、ACL、xattr、
setuid/setgid/sticky 位、硬链接关系与稀疏文件默认不保留，可通过 `CopyOptions`
按需开启：

| 选项 | 作用 | 默认 |
| --- | --- | --- |
| `NoSync` | 跳过 fsync，换取吞吐 | false |
| `PreserveOwner` | `chown`/`lchown` 复制属主与属组；通常需要 root | false |
| `PreserveModeBits` | 额外保留 setuid/setgid/sticky 位 | false |
| `PreserveXattrs` | 复制扩展属性（Linux；跳过 POSIX ACL，`security.*` 随普通 xattr 复制；其他平台静默跳过） | false |
| `PreserveHardlinks` | 同一棵 `CopyDir` 树内保留硬链接关系（回退为独立复制） | false |
| `Sparse` | Linux 上用 SEEK_DATA/SEEK_HOLE 保持稀疏，不支持时回退普通复制 | false |

保留属主时执行顺序为 `chown` → `chmod`，避免 `chown` 清除 setuid/setgid 位。
符号链接只保留属主（lchown）；可移植 API 无法修改链接自身 mtime。

## 符号链接与同步语义

- `CopyFile` 跟随源符号链接复制其目标内容，目标位置写入普通文件；`CopyDir`、
  `SyncNewFiles` 与 `Move` 则按 POSIX 语义处理链接本身（复制/移动链接，不跟随）。
  需要复制链接目标内容时，请调用方先 `EvalSymlinks`。
- `SyncNewFiles` 遇到目标已存在的**不同类型**条目时不覆盖、不报错：源文件/链接
  对目标目录、源目录对目标普通文件或符号链接，均保留目标现状，并计入
  `SyncStats.Conflicts`；`CopyDir` 在同名类型冲突（目录对文件/链接）时返回
  `ErrTypeConflict`（同时满足 `ErrPathExist`）。
- `SyncNewFiles` 复制符号链接时使用“不存在才创建”的原子语义，不会为了创建
  链接而删除并发写入的同名普通文件。
- 目标位置是符号链接时不会跟随：`CopyFile`/`WriteReaderToFile`/`Move` 用新
  文件或链接替换链接本身，`CopyDir` 直接返回 `ErrSymlink`，避免写入链接指向
  的目录。

## 性能与持久化

`CopyFile` / `CopyDir` / `SyncNewFiles` 默认对每个新文件执行 `fsync`，并在文件
落盘后同步其父目录；目录创建本身以及后续 `Chmod`/`Chtimes` 不再额外同步，因此
崩溃后空目录或目录元数据可能回退到上一次检查点。批量复制小文件时这些同步是
主要开销。对缓存、构建产物等可重建数据可使用 `CopyOptions{NoSync: true}`
（`CopyFileWithOptions` 等）跳过同步，吞吐可显著提升，但崩溃时可能丢失最近
写入。基准测试：

```bash
GOWORK=off go test -bench 'BenchmarkCopy(File|Dir)$' -run '^$' ./...
```

## 错误与部分成功语义

- 错误文案为英文，底层原因通过 `%w` 保留。可用 `errors.Is` 判断的错误包括：
  - `context.Canceled` / `context.DeadlineExceeded`；
  - `os.ErrExist` 与 `ErrPathExist`：`WriteReaderToFile` 在 `overwrite=false`
    且目标已存在（普通文件）时，错误同时满足两者，消息为单行
    `file already exists: <path>`；`CopyFile` 没有覆盖开关（始终覆盖），只有
    拼接后的同名目标是目录时返回 `ErrTypeConflict` 与 `ErrPathExist`；
    `Mkdir`/`MkdirAll` 目标已存在但非目录、`WriteReaderToFile` 任意模式下
    目标是目录时返回 `ErrPathExist`（并说明 `destination path is a directory`）；
  - `ErrDestinationInsideSource`（目标位于源内部，或 `Move` 的目标链接解析后
    与源指向同一文件）；
  - `ErrIsDirectory` / `ErrNotRegular` / `ErrSymlink` / `ErrTypeConflict` /
    `ErrDirectoryNotEmpty`（见 `doc.go` 中的说明）；
  - `ErrProtectedPath`：`SafeRemoveAll` 因系统目录、父目录/自身是当前工作
    目录、调用方 `AdditionalProtected`、包含挂载点，或 Linux 上挂载表不可读
    （fail-closed）而拒绝删除；拒绝受保护
    系统目录的子目录时，错误信息会提示可用 `AllowSystemSubdirs` 放行；
  - `ErrPartialMove`：`Move` 跨文件系统时目标已写入、但删除源失败；此时错误
    同时满足 `ErrPartialMove` 与底层原因（如 `os.ErrPermission`）。
- 同一错误同时满足多个哨兵（如 `ErrTypeConflict` 与 `ErrPathExist`）时，错误
  消息保持单行，便于日志与命令行输出。
- `Move` 跨文件系统时先完整写入目标，再删除源。若删除源失败，目标已更新且源
  仍保留，函数返回满足 `ErrPartialMove` 的错误，消息中说明“目标已写入”；调用方
  可据此决定是否重试清理源。`Move` 在目标位置已存在文件时是覆盖语义（`rename` 原子替换）。
- 同一文件系统上的 `Move`、`CopyFile`/`WriteReaderToFile` 的 `rename`、
  `WriteReaderToFile` 的临时文件写入完成后都会 `fsync` 目标目录；`Move` 的
  源/目标父目录不同时还会尽力同步源父目录：源目录不可读（`rename` 只需写+执行
  权限）时跳过该同步，避免移动已生效后因 `EACCES` 报错；其余 `fsync`
  失败时，数据文件已经可见但函数返回错误（可能被视为“部分成功”）；调用方
  应以目标文件内容与错误同时判断。`Remove`/`RemoveAll` 不 `fsync` 父目录，
  崩溃后删除操作可能回滚。
- `CopyDir` / `SyncNewFiles` 在复制过程中失败时：若目标目录是本次调用新建的，
  会尽力删除；若目标原本已存在，则已复制的条目保留，不会回滚用户已有数据。
  深层树的错误只逐层附加当前条目名，完整路径由最内层错误给出，避免错误消息
  长度随深度平方增长。

## 安全说明

- `SafeRemoveAll` 拒绝挂载点本身，以及**包含挂载点的目录**（Linux 上通过
  `/proc/self/mountinfo` 识别任意挂载点，包括 bind mount；删除祖先目录会先递归
  进入挂载卷并清空内容，最后才在挂载点得到 `EBUSY`，因此必须提前拒绝；其他 Unix
  平台只能依赖内置保护列表，无法通用探测挂载点）、Unix 系统目录及其子树（`/usr`、`/etc`、`/var`、
  `/root`、`/home`、`/opt`、`/srv` 等）、macOS 系统目录与敏感子树（`/System`、
  `/Library`、`/Applications`、`/Users`、`/Volumes`、`/private/etc`、
  `/private/var/{root,db,log,...}` 等）；macOS 上 `/var`、`/private` 本身只做精确
  保护，避免误伤 `/var/folders` 临时目录；Linux 上 `/var` 属于整棵受保护子树，
  `/var/tmp/x` 同样会被拒绝。Linux 上读取挂载表失败时按 fail-closed 处理：返回
  包装 `ErrProtectedPath` 的错误并拒绝删除，而不是在无法确认挂载点时继续递归。
  会解析父目录中的符号链接，路径本身是符号
  链接时只删除链接。所有拒绝都满足 `ErrProtectedPath`，便于调用方区分“路径受保
  护”和真正的 I/O 失败。它是防止误删的 best-effort 保护，不承诺抵御并发 symlink
  替换。macOS 上路径比较会忽略大小写，避免 `/Users` 与 `/users` 绕过检查。
  受保护系统目录的**子目录**（如 `/home/u/cache`）默认也会被拒绝；确认目标
  安全后可显式放行：

  ```go
  err := fileutils.SafeRemoveAllWithOptions(ctx, "/home/u/cache",
      fileutils.SafeRemoveOptions{AllowSystemSubdirs: true})
  ```

  挂载点保护没有对应开关：含有挂载点的目录应先卸载或在业务层处理。
- `RemoveAll` 不提供系统目录、cwd 或挂载点保护，且同样是基于路径的
  best-effort 操作；检查与删除之间存在 TOCTOU 窗口，不构成抵御并发符号链接
  替换的安全边界，调用方必须自行确认来源可信。
- `WriteReaderToFile`、`WritePrivateKeyFile`、`CopyFile` 使用临时文件 + `rename`，
  失败不会留下半个目标文件，也不会跟随目标符号链接写入链接指向的位置。
- `WritePrivateKeyFile` 只对本次新建的父目录收紧到 0700；已存在目录（尤其是
  cwd、`/tmp`）不会被修改；目录本身是符号链接时拒绝，父路径中的符号链接会被
  解析并写入真实目录。该函数不会检查
  已存在目录是否可被其他用户写入——若目录权限为 0777 等宽松值，私钥安全性
  由调用方负责，写入前请自行确认目录权限。
- 私钥读取要求普通文件、属主为当前有效用户、group/other 权限为空（0600 或更
  严格），并在打开后再次校验 inode 与权限，避免 TOCTOU。属主必须等于当前
  有效用户，因此 root 无法读取其他用户拥有的私钥。

## 约束与不适用场景

- **Go 版本**：模块 `go.mod` 声明 `go 1.27.0`，需要 Go 1.27.0 或更高版本构建；
- **平台**：仅类 Unix（`//go:build unix`），依赖 POSIX 权限位、符号链接与
  `O_NOFOLLOW` 语义；
- **元数据**：默认不保留属主、ACL、xattr、setuid/setgid 位、硬链接关系与稀疏
  文件；可按需开启 `CopyOptions` 的保留项（Linux/macOS 上受权限与文件系统限制）。
  需要完整 ACL、大文件或严格稀疏复制时，仍建议 `rsync -a` / `cp -a`；
- **取消语义**：只有可能长时间运行的操作接收 `context.Context`（复制、同步、
  移动、递归删除、目录列举、流式写入）；单文件复制在每次读取前检查 ctx，
  目录复制在条目之间检查，因此单个大文件也能在中途取消；`Mkdir`、`MkdirAll`、
  `Remove`、`RemoveEmptyDir`、`GetFileInfo`、`ValidatePath`、`EnsureParentDir`
  等快速操作不再要求 ctx，减少调用样板；
- **安全边界**：`SafeRemoveAll` 是防误删的 best-effort 检查，不抵御并发
  symlink 替换（TOCTOU）；`RemoveAll` 不提供任何保护；私钥写入要求调用方自行
  确认已存在目录的权限。

## 测试

```bash
cd fileutils
GOWORK=off go test -race -count=1 ./...
GOWORK=off go test -coverprofile=coverage.out ./...
GOWORK=off go vet ./...

CI 对 `fileutils` 执行 `go test -race` 与 `golangci-lint`，并要求语句覆盖率
不低于 87%。
```

跨文件系统行为（`Move` 的 `EXDEV` 降级路径、`WriteReaderToFile` 的硬链接退化
路径）的测试在 `/dev/shm` 可用时执行，否则自动跳过。

需要非 root 权限、可读目录报错（EISDIR）或特定 umask 的测试会在前提不满足时
自动 `t.Skip`；FreeBSD 等未在 CI 运行测试的 Unix 平台仅保证可构建。

变更记录见 [CHANGELOG.md](./CHANGELOG.md)。
