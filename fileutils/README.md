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
| `CopyFile(ctx, src, dst)` | 复制单个文件；同目录临时文件 + `rename` 原子替换，保留源权限与 mtime；`dst` 是目录时自动拼接文件名；目标为符号链接时替换链接本身；解析后与源指向同一路径时直接 no-op |
| `CopyDir(ctx, src, dst, copyContents)` | 复制目录树；源目录本身不能是符号链接，树内符号链接按链接本身复制；文件/目录同名类型冲突返回 `ErrPathExist` 而不是嵌套；解析后与源指向同一路径时 no-op（包括 `dst` 是指向 `src` 的符号链接；此时返回成功但不复制，若需按独立目录处理请先 `EvalSymlinks`）；目录层级上限 100 |
| `SyncNewFiles(ctx, src, dst, copyContents)` | 只复制目标中不存在的条目，已存在则跳过；并发创建同名文件也不会覆盖；失败时删除本次新建的目标，目录层级上限 100 |
| `Move(ctx, src, dst)` | 重命名；仅在真正的跨文件系统错误（`EXDEV`）时降级为复制 + 删除源 |
| `Remove(ctx, path)` | 删除文件或空目录；路径不存在返回 nil；悬空符号链接会被删除 |
| `RemoveAll(ctx, path)` / `SafeRemoveAll(ctx, path)` | 递归删除；支持上下文取消；`SafeRemoveAll` 额外拒绝系统目录、当前工作目录及其父目录 |
| `RemoveEmptyDir(ctx, path)` | 仅删除空目录；路径不存在返回 nil |
| `Mkdir(ctx, path, perm)` / `MkdirAll(ctx, path, perm)` | 创建单层/多层目录；已存在但非目录返回 `ErrPathExist`；两者都不跟随最终路径的符号链接（链接即使指向目录也返回 `ErrPathExist`） |
| `EnsureParentDir(ctx, dstPath)` | 递归创建目标路径的所有父目录，权限固定 0755；采用 `os.MkdirAll` 语义，会跟随父路径中的符号链接 |
| `WriteReaderToFile(ctx, r, path, mode, overwrite)` | 原子写入；`overwrite=false` 通过硬链接保证不覆盖并发创建的文件，无硬链接文件系统退化为 `O_EXCL` 复制并恢复 mtime；目标已存在时错误同时满足 `os.ErrExist` 与 `ErrPathExist`；`overwrite=true` 且目标是目录时返回 `ErrPathExist` |
| `ReadPrivateKeyFile(path)` | 私钥安全读取：拒绝符号链接、检查属主与权限、限制大小、`O_NOFOLLOW` 打开并校验 inode 未被替换 |
| `WritePrivateKeyFile(path, data)` | 私钥原子写入（0600）；拒绝符号链接目录；只收紧本次新建的父目录到 0700，已存在目录保持原权限 |
| `ListFileInfo(ctx, path)` | 递归列举文件信息（含 mode、符号链接标记，深度上限 64；不跟随符号链接） |
| `GetFileInfo(ctx, path)` | 获取单个路径的 `os.FileInfo`（使用 `Lstat`，不跟随末尾符号链接） |
| `ValidatePath(ctx, path)` | 校验路径非空、不含 NUL、不包含真正的相对逃逸（清理后为 `..` 或以 `../` 开头） |
| `ErrPathExist` / `ErrDestinationInsideSource` | 可用 `errors.Is` 判定的哨兵错误 |

## 目录复制语义

`CopyDir` / `SyncNewFiles` 的 `copyContents` 参数与 `cp -r` 对齐：

- `copyContents=true`：把 `src` 内的内容复制到 `dst`，类似 `cp -r src/. dst`；
- `copyContents=false`：`dst` 不存在时复制为 `dst`；`dst` 是已存在目录时复制为 `dst/<src 目录名>`。

目标位于源路径内部时返回 `ErrDestinationInsideSource`，不会递归复制自身。

复制**只保证**文件内容、权限位（mode）与 mtime 一致；属主/属组、ACL、xattr、
setuid/setgid/sticky 位、硬链接关系与稀疏文件不会被保留。

## 错误与部分成功语义

- 路径校验失败、上下文取消、类型冲突等错误均可用 `errors.Is` 判断：
  - `context.Canceled` / `context.DeadlineExceeded`；
  - `os.ErrExist` 与 `ErrPathExist`：`CopyFile`/`WriteReaderToFile` 声明不覆盖
    且目标已存在（普通文件）时，错误同时满足两者，消息为单行
    `文件已存在: <path>`；`Mkdir`/`MkdirAll` 目标已存在但非目录、
    `WriteReaderToFile` 任意模式下目标是目录时返回 `ErrPathExist`（并说明
    “目标路径是目录”）；
  - `ErrDestinationInsideSource`（目标位于源内部）。
- `Move` 跨文件系统时先完整写入目标，再删除源。若删除源失败，目标已更新且源
  仍保留，函数返回错误并在消息中说明“目标已写入”；调用方可据此决定是否重试
  清理源。`Move` 在目标位置已存在文件时是覆盖语义（`rename` 原子替换）。
- `CopyDir` / `SyncNewFiles` 在复制过程中失败时：若目标目录是本次调用新建的，
  会尽力删除；若目标原本已存在，则已复制的条目保留，不会回滚用户已有数据。

## 安全说明

- `SafeRemoveAll` 拒绝卷根目录、Unix 系统目录及其子树（`/usr`、`/etc`、`/var`、
  `/root`、`/home`、`/opt`、`/srv` 等）、macOS 系统目录与敏感子树（`/System`、
  `/Library`、`/Applications`、`/Users`、`/Volumes`、`/private/etc`、
  `/private/var/{root,db,log,...}` 等）；`/var`、`/private` 本身只做精确保护，
  避免误伤 `/var/folders` 临时目录。会解析父目录中的符号链接，路径本身是符号
  链接时只删除链接。它是防止误删的 best-effort 保护，不承诺抵御并发 symlink
  替换。macOS 上路径比较会忽略大小写，避免 `/Users` 与 `/users` 绕过检查。
- `WriteReaderToFile`、`WritePrivateKeyFile`、`CopyFile` 使用临时文件 + `rename`，
  失败不会留下半个目标文件，也不会跟随目标符号链接写入链接指向的位置。
- `WritePrivateKeyFile` 只对本次新建的父目录收紧到 0700；已存在目录（尤其是
  cwd、`/tmp`）不会被修改，且父目录是符号链接时直接拒绝。该函数不会检查
  已存在目录是否可被其他用户写入——若目录权限为 0777 等宽松值，私钥安全性
  由调用方负责，写入前请自行确认目录权限。
- 私钥读取要求普通文件、属主为当前有效用户、group/other 权限为空（0600 或更
  严格），并在打开后再次校验 inode 与权限，避免 TOCTOU。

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
