# fileutils 变更记录

## Unreleased

### 破坏性变更

- 仅支持类 Unix 系统（`//go:build unix`）：删除 Windows、plan9、js/wasm 的
  fallback 与 Windows 专用实现；非 Unix 平台无法编译本包。
- 移除 `EnsureDir`：请改用 `MkdirAll`（或在写入前调用 `EnsureParentDir`）。
- 移除 `CleanPath`、`IsSameFile`：请直接使用 `filepath.Clean` / `os.SameFile`。
- `EnsureParentDir` 不再接受可变权限参数，父目录权限固定为 0755。
- 移除对 `emperror.dev/errors` 的依赖，全部错误改用标准库 `errors` / `fmt`
  包装，保留 `errors.Is` / `errors.As` 语义。
- `MkdirAll` 与 `os.MkdirAll` 的幂等语义有意不同：最终路径是符号链接（即使
  指向目录）或非目录时返回 `ErrPathExist`；从标准库迁移的调用方需注意。
- `WriteReaderToFile` 在 `overwrite=false` 且目标是目录时，错误由同时包含
  `os.ErrExist` 改为只包含 `ErrPathExist`（并说明“目标路径是目录”）；依赖
  `errors.Is(err, os.ErrExist)` 判断目录冲突的调用方需改用 `ErrPathExist`。

### 修复

- `WriteReaderToFile` 从不覆盖写入时返回的错误现在同时满足
  `errors.Is(err, os.ErrExist)` 与 `errors.Is(err, ErrPathExist)`，消息包含真实
  路径，不再输出字面 `%s`。
- 硬链接不可用时 `createExclusiveFromTemp` 的退化路径会恢复临时文件的 mtime。
- macOS 上路径保护比较忽略大小写，避免 `/Users` 被写成 `/users` 绕过。
- `WritePrivateKeyFile` 先 `mkdir` 再判断：并发创建目录时不会 chmod 已存在
  目录；已存在目录的权限始终保持不变。
- `ValidatePath` 只拒绝真正的相对逃逸：`a/../b` 这样的路径合法，
  `../escape` 仍被拒绝。
- `GetFileInfo` 改用 `Lstat`，与其他函数的“不跟随末尾符号链接”语义一致。
- `CopyFile` 重复复制同一文件（或硬链接）时直接返回成功，不再执行无意义复制。
- 修复若干错误路径的清理与上下文取消处理，补充错误上下文。

### 复审修复（P2/P3）

- `MkdirAll` 与 `Mkdir` 语义对齐：不跟随最终路径的符号链接，链接（即使指向
  目录）或悬空链接返回 `ErrPathExist`；`EnsureParentDir` 明确保留
  `os.MkdirAll` 的“跟随父路径符号链接”语义。
- `CopyFile`、`CopyDir` 解析符号链接后指向同一路径时直接 no-op，修复
  `CopyFile(link, link)` 把链接替换成普通文件、以及 `CopyDir(src, src, true)`
  误报“目标位于源内部”的问题。
- `copyFile` 不覆盖且目标已存在时的错误改用 `errFileExists`，同时满足
  `errors.Is(err, os.ErrExist)` 与 `errors.Is(err, ErrPathExist)`。
- `WriteReaderToFile` 统一用一次 `Lstat` 检查：不覆盖且目标已存在返回双哨兵
  错误；覆盖模式且目标是目录返回 `ErrPathExist` 并说明原因。
- `createExclusiveFromTemp` 退化路径在复制完成后恢复临时文件的权限位
  （`Chmod`），不再只依赖 umask。
- gosec 误报处添加 `#nosec` 说明；CI 覆盖率门禁从 80% 提高到 85%。

### 五项 P3 修复

- “目标已存在”错误改为自定义 `fileExistsError`：`Error()` 输出单行
  `文件已存在: <path>`，`Unwrap() []error` 同时提供 `os.ErrExist` 与
  `ErrPathExist`，不再使用会插入换行的 `errors.Join`。
- 覆盖率门禁由 85% 提高到 86%；补充 `RemoveAll`、
  无权限目录、私钥目录同步失败、`MkdirAll` 失败等错误分支测试。
- `CopyDir` 的 `dst` 解析后与 `src` 相同（包括 `dst` 是指向 `src` 的符号链接）
  时明确为 no-op，并在文档中说明；需要按独立目录处理时调用方应先
  `EvalSymlinks`。
- `MkdirAll` 与 `os.MkdirAll` 的语义差异记入“破坏性变更”。
- 平台相关测试增加前提探测：读取目录不报错时跳过 EISDIR 用例，非 root /
  `/dev/shm` 不可用时自动跳过；README 说明 FreeBSD 仅保证构建。

### 遗留 P3 优化

- `WriteReaderToFile` 在 `overwrite=false` 且目标是目录时，与覆盖模式一样返回
  `ErrPathExist` 并说明“目标路径是目录”，不再笼统报“文件已存在”。
- README 平台说明更准确：`go build .` 会报 build constraints，而
  `go build ./...` 可能静默跳过无文件的包。
- README/CHANGELOG 不再硬编码实测覆盖率数字，只保留覆盖率门禁要求，避免测试
  增删后文档过期。
- 覆盖率门禁由 86% 提高到 87%，补充 `RemoveAll` 中间取消/权限失败、私钥打开
  失败、私钥替换目录等错误分支测试。
- README 安全说明补充：`WritePrivateKeyFile` 不检查已存在目录是否世界可写，
  调用方需自行确保目录权限。

### 测试与文档

- 删除 Windows 相关实现与测试，清理仅 Windows 生效的测试分支；新增跨设备
  移动（文件/目录/符号链接）、退化路径 mtime、私钥边界与权限、删除/列举/
  错误分支测试；语句覆盖率提升到 86% 以上，CI 覆盖率门禁后续提高到 87%。
- 新增模块内 `LICENSE`、`CHANGELOG.md`；README 重写为 Unix-only 说明，并记录
  复制不保留的元数据、`Move` 部分成功语义与安全边界。
- CI 增加覆盖率与 `golangci-lint` 检查；交叉构建目标改为 Linux/macOS/FreeBSD。
