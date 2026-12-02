# fileutils

通用文件与目录工具包，模块路径：

```text
github.com/keron-8620/go-pkg/fileutils
```

包名为 `fileutils`，可直接导入：

```go
import "github.com/keron-8620/go-pkg/fileutils"
```

## 能力概览

| 函数 | 说明 |
| --- | --- |
| `CopyFile(ctx, src, dst)` | 复制单个文件；同目录临时文件 + `rename` 原子替换，保留源权限与 mtime；`dst` 是目录时自动拼接文件名 |
| `CopyDir(ctx, src, dst, copyContents)` | 复制目录树；源目录本身不能是符号链接，树内符号链接按链接本身复制；文件/目录同名类型冲突会报错而不是嵌套；目录层级上限 100 |
| `SyncNewFiles(ctx, src, dst, copyContents)` | 只复制目标中不存在的条目，已存在则跳过；失败时删除本次新建的目标，目录层级上限 100 |
| `Move(ctx, src, dst)` | 重命名；仅在真正的跨文件系统错误时降级为复制 + 删除，临时路径唯一 |
| `Remove(ctx, path)` / `RemoveAll(ctx, path)` / `SafeRemoveAll(ctx, path)` | 删除文件、目录树；`RemoveAll` 支持上下文取消与悬空符号链接，并拒绝删除当前工作目录 |
| `RemoveEmptyDir(ctx, path)` | 仅删除空目录 |
| `Mkdir` / `MkdirAll` / `EnsureDir` / `EnsureParentDir` | 创建目录；`EnsureParentDir` 会递归创建全部父目录 |
| `WriteReaderToFile(ctx, r, path, mode, overwrite)` | 原子写入；`overwrite=false` 通过硬链接保证不会覆盖并发创建的文件，无硬链接平台退化为 `O_EXCL` 复制 |
| `ReadPrivateKeyFile(path)` / `WritePrivateKeyFile(path, data)` | 私钥安全读写：拒绝符号链接、检查属主/权限、原子替换、fsync；只收紧本次新建的目录 |
| `ListFileInfo(ctx, path)` | 递归列举文件信息（含 mode、符号链接标记，深度上限 64） |
| `ValidatePath(ctx, path)` / `CleanPath(path)` | 路径校验与清理 |

## 目录复制语义

`CopyDir` / `SyncNewFiles` 的 `copyContents` 参数与 `cp -r` 对齐：

- `copyContents=true`：把 `src` 内的内容复制到 `dst`，类似 `cp -r src/. dst`；
- `copyContents=false`：`dst` 不存在时复制为 `dst`；`dst` 是已存在目录时复制为 `dst/<src 目录名>`。

目标位于源路径内部时返回 `ErrDestinationInsideSource`，不会递归复制自身。

## 安全说明

- `SafeRemoveAll` 拒绝卷根目录、Unix 系统目录及其子树（`/usr`、`/etc`、`/var`、`/root`、`/home`、`/opt`、`/srv` 等）、macOS 系统目录与敏感子树（`/System`、`/Library`、`/Applications`、`/Users`、`/Volumes`、`/private/etc`、`/private/var/{root,db,log,...}` 等；`/var`、`/private` 本身只做精确保护，避免误伤 `/var/folders` 临时目录），以及 Windows 系统目录与用户目录；会解析父目录中的符号链接，路径本身是符号链接时只删除链接。它是防止误删的 best-effort 保护，不承诺抵御并发 symlink 替换。
- `WriteReaderToFile`、`WritePrivateKeyFile`、`CopyFile` 使用临时文件 + `rename`，失败不会留下半个目标文件，也不会跟随目标符号链接写入链接指向的位置。
- Windows 的 `os.FileMode` 不表示 ACL，`ReadPrivateKeyFile` 在 Windows 上跳过 Unix 权限位检查，私钥保密性应由 ACL 保证；Windows 文件替换使用 `MoveFileEx(MOVEFILE_REPLACE_EXISTING)`，不再先删旧文件。
- `WritePrivateKeyFile` 只对本次新建的父目录收紧到 0700；已存在目录（尤其是 cwd、`/tmp`）不会被修改，且父目录是符号链接时直接拒绝，调用方应自行保证目录私密性。

## 平台支持

- Linux / macOS / Windows / plan9 均可编译；
- 交叉编译示例：

```bash
GOWORK=off GOOS=windows GOARCH=amd64 go build ./...
GOWORK=off GOOS=plan9 GOARCH=amd64 go build ./...
```

## 测试

```bash
GOWORK=off go test -race -count=1 ./...
GOWORK=off go vet ./...
```
