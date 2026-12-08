# fileutils 变更记录

## [0.1.0] - 2026-12-08

### 复审修复（第五批）

- `Move` 拒绝“最终目标是符号链接且解析后与源指向同一文件”的情况并返回
  `ErrDestinationInsideSource`。此前同设备 `rename` 会替换链接（行为与
  `CopyFile` 的自复制 no-op 不一致），跨设备降级路径则因 `copyFileOpts` 的
  同一路径 no-op 被当作复制成功，随后删除源，只留下悬空链接并丢失副本。
- Linux 上 `SafeRemoveAll` 读取挂载表失败时改为 fail-closed：返回包装
  `ErrProtectedPath` 的错误并拒绝删除，而不是把“无法确认挂载点”当成“没有
  挂载点”继续递归清理。
- `CopyFile` 在 `fsync` 之前恢复 mtime，避免崩溃后数据已落盘而 mtime 仍是
  临时文件时间；不覆盖与覆盖两条路径统一为“应用元数据 → 同步父目录”，
  不再在元数据写入前同步目录项。
- 文档补充 `WriteReaderToFile` 同样替换目标链接、Linux 与 macOS 的 `/var`
  保护差异，以及挂载表不可读时的拒绝语义。

### 复审修复（第四批）

- 同设备 `Move` 在源父目录与目标父目录不同时同步两侧目录项；源目录不可读
  （仅写+执行权限，`rename` 本身允许）时跳过源侧同步，避免 `rename` 已生效、
  文件已移动后因打开目录做 fsync 报 `EACCES`；其余 fsync 错误仍返回。
- 补契约测试锁定目录 fsync 的 `EINVAL` 容忍（与 `serializer` 相同）以及私钥
  `open` 的 `O_NONBLOCK` 行为。

### 复审修复（第三批）

- `SafeRemoveAllWithOptions` 新增“受保护路径的祖先”判定：`AdditionalProtected`
  同时拒绝删除保护路径本身、其子路径与祖先目录，避免 `SafeRemoveAll(parent)`
  连带删除受保护树；与挂载点保护的双向语义一致。
- `CopyFile` 的 `chmod` 移到数据复制完成之后：临时文件以 `0600` 创建，复制
  期间崩溃也不会留下带源文件宽权限的半写文件。
- 跨设备 `Move` 在删除源后同时同步源父目录与目标父目录，避免崩溃后源条目
  “复活”造成重复数据。

### 复审修复（第二批）

- 单文件复制改用 `ctxReader` 逐块检查 `context.Context`：`CopyFile`/`CopyDir`
  复制大文件途中也能及时取消；删除无注入点的 `ioCopyBuffer` 薄封装。
- `CopyDir`/`SyncNewFiles` 改用 `mkdirExclusive`（`os.Mkdir` + `EEXIST` 判定）
  确认目标目录是否由本次调用创建，修复“检查与创建之间其他进程创建了目标目录、
  随后复制失败会整体删除对方数据”的竞态；缺失的父目录固定按 0755 创建。
- `SafeRemoveAll` 拒绝受保护系统目录的子目录时，错误信息提示可用
  `AllowSystemSubdirs` 放行。
- `PreserveXattrs` 跳过 POSIX ACL（`system.posix_acl_*`），`security.*` 标签
  仍按普通 xattr 复制，与“ACL 默认不保留”的文档一致。
- 多哨兵错误改用自定义 `Unwrap() []error` 的单行错误实现，替换全部
  `errors.Join` 用法（类型冲突、空目录删除、跨设备部分移动），日志不再混入
  换行。
- 文档补充：取消粒度、目标符号链接语义、已存在目标目录元数据不变、
  `RemoveAll` 的 TOCTOU 说明、root 读取其他用户私钥的限制。

### 重构（无向后兼容）

本项目仍处于早期开发阶段，本轮按“不向后兼容”原则重构：

- 移除快速操作的 `context.Context` 参数：`ValidatePath`、`GetFileInfo`、
  `EnsureParentDir`、`Mkdir`、`MkdirAll`、`Remove`、`RemoveEmptyDir` 的调用
  方需去掉 ctx 实参；复制、同步、移动、递归删除、目录列举与流式写入仍保留 ctx。
- 扩展 `CopyOptions`：新增 `PreserveOwner`、`PreserveXattrs`、
  `PreserveHardlinks`、`PreserveModeBits`、`Sparse`；保留项默认关闭，零值行为
  与旧版一致（仍执行 fsync）。
- `SyncStats` 新增 `Dirs` 字段，统计本次新建的目录数（含新建的目标根目录）。
- 文件布局调整：`CopyOptions` 移到 `options.go`，同步相关代码移到 `sync.go`，
  元数据/稀疏复制辅助代码在 `metadata_unix.go` / `metadata_linux.go` /
  `metadata_other.go`；公共 API 不变。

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

### 评估修复（P0/P1/P2/P3）

- **P0 数据丢失**：`Move` 的符号链接防护改为按 `rename` 语义解析目标父目录
  （`resolvedRenameDest`），修复目标经符号链接父目录间接指向链接目标时把目标
  文件替换成自指链接的问题；补充直接路径、符号链接父目录与 `EXDEV` 分支回归
  测试。
- **P1 性能**：新增 `CopyOptions{NoSync: true}` 与
  `CopyFileWithOptions` / `CopyDirWithOptions` / `SyncNewFilesWithOptions`，
  允许缓存、构建产物等可重建数据跳过逐文件 `fsync`；默认行为不变（持久化），
  并新增基准测试量化差异。
- **P2 权限**：`WriteReaderToFile` 覆盖已有普通文件时取原权限位与 `mode` 的
  交集（不再把 0600 悄悄放宽为 0644，同时允许显式收紧），父目录改用
  `EnsureParentDir` 以 0755 创建（原先 0750）。
- **P2 安全**：`SafeRemoveAll` 在 Linux 上解析 `/proc/self/mountinfo`，拒绝
  删除任意挂载点（包括 bind mount）；路径本身是符号链接时仍只删除链接。非
  Linux 平台保持 best-effort，并在 README 中说明差异。
- **P3**：`CopyDir` / `SyncNewFiles` 深度检查统一为“含起始目录最多 100 层”；
  深层树错误逐层只附加条目名，错误消息长度不再随深度平方增长；`SyncNewFiles`
  复制符号链接改用“不存在才创建”的原子语义，消除先 `Lstat` 再 `Remove` 的
  并发窗口；`CopyFile` 跟随源链接而目录复制/移动不跟随、`SyncNewFiles` 对
  类型冲突静默跳过、`rename` 后 `fsync` 失败可能表现为部分成功等语义写入
  README。
- 新增 P0 回归、挂载点解析、权限保留、大小写敏感文件系统同级文件与
  `NoSync` 行为测试，以及复制性能基准。

### 复查修复（P2/P3）

- `WriteReaderToFile` 覆盖已有普通文件改为取原权限位与 `mode` 的交集：既不会把
  0600 悄然放宽为 0644，也允许调用方显式收紧 0644→0600；`mode=0` 时保留原权限。
  文档与测试覆盖放宽、收紧和取交集三种情况。
- `SafeRemoveAll` 在 Linux 上同时拒绝“包含挂载点的目录”。此前只检查路径本身
  是否为挂载点，删除挂载点的祖先目录会先递归进入挂载卷并清空内容，最后才在
  挂载点得到 `EBUSY`；新增 mountinfo 后代匹配与回归测试。
- `SyncNewFiles` 的行为与文档对齐：源目录对目标普通文件或符号链接同样静默
  跳过（不再报错），目录条目类型冲突直接跳过；相应更新覆盖率测试。
- `SyncNewFilesWithOptions` 单文件源正确传递 `opts`，`NoSync: true` 不再被忽略。
- 测试对 umask 更稳健：预创建文件显式 `Chmod`；0755 断言在限制性 umask 下
  跳过；`/proc/self/mountinfo` 不可读时挂载点测试跳过。新增挂载点祖先、权限
  交集、`SyncNewFiles` 类型冲突与 `resolvedRenameDest` 回退测试。
- 语句覆盖率提升到 87.8%。

### 测试与文档

- 删除 Windows 相关实现与测试，清理仅 Windows 生效的测试分支；新增跨设备
  移动（文件/目录/符号链接）、退化路径 mtime、私钥边界与权限、删除/列举/
  错误分支测试；语句覆盖率提升到 86% 以上，CI 覆盖率门禁后续提高到 87%。
- 新增模块内 `LICENSE`、`CHANGELOG.md`；README 重写为 Unix-only 说明，并记录
  复制不保留的元数据、`Move` 部分成功语义与安全边界。
- CI 增加覆盖率与 `golangci-lint` 检查；交叉构建目标改为 Linux/macOS/FreeBSD。

### 改进建议 1–8 与剩余 P2/P3

- **破坏性变更**：错误文案由中文改为英文（底层错误仍通过 `%w` 保留，可用
  `errors.Is`/`errors.As` 判断）；`SyncNewFiles` 与 `SyncNewFilesWithOptions`
  的返回值由 `error` 改为 `(SyncStats, error)`；新增哨兵 `ErrIsDirectory`、
  `ErrNotRegular`、`ErrSymlink`、`ErrTypeConflict`、`ErrDirectoryNotEmpty`；
  新增 `MoveWithOptions`、`SafeRemoveOptions`、`SafeRemoveAllWithOptions`。
- 新增 `errors.go` 集中定义哨兵错误；`CopyFile`、`CopyDir`、`Move`、
  `WritePrivateKeyFile`、`RemoveEmptyDir` 的主要失败分支用 `%w` 包装对应
  哨兵（`CopyDir` 类型冲突同时满足 `ErrTypeConflict` 与 `ErrPathExist`）。
- 修复 `CopyFile` 的 TOCTOU：先 `Stat` 分类、再 `Open`、最后 `fstat` 并用
  `os.SameFile` 校验 inode 未在检查与打开之间被替换；源是 FIFO 时仍返回
  `ErrNotRegular` 而不会阻塞在 `open` 上。
- `CopyDir` 覆盖已存在符号链接时改用原子 `replaceSymlink`（同目录临时链接 +
  `rename`），不再先 `Remove` 再 `Symlink`，中断时不会留下目标缺失的窗口。
- `Move` 跨文件系统降级路径重写：普通文件直接写入目标一次（不再经历外层临时
  文件与 `CopyFile` 内层临时文件的双重写入）；目录降级复用
  `CopyDirWithOptions`；符号链接降级用原子 `replaceSymlink`；新增
  `MoveWithOptions` 支持 `NoSync`，`rename` 快路径与删除源后按选项决定是否
  同步目录。
- `SafeRemoveAll` 增加可选项：`AdditionalProtected` 追加保护路径，
  `AllowSystemSubdirs` 允许删除受保护系统目录下的用户子目录（例如
  `/home/user/tmp`），默认行为不变；`compactPaths` 去重改为按目标 `goos`
  规范化（不再使用运行时 `runtime.GOOS`）。
- `WritePrivateKeyFile` 在写入前用 `EvalSymlinks` 解析父目录，确保临时文件、
  `rename` 与目录同步都发生在真实目录上，避免经父目录符号链接写到意外位置。
- 删除死代码 `isMountPoint`（Linux 实现与其非 Linux 桩），其测试一并移除。
- 统一目录深度上限为 `maxTreeDepth = 100`（`ListFileInfo` 由 64 调整为
  100，与复制/同步/移动一致）。
- `RemoveEmptyDir` 对非空目录返回 `ErrDirectoryNotEmpty`（同时保留底层
  `ENOTEMPTY`），对非目录返回 `ErrIsDirectory`。
- 补充测试：哨兵 `errors.Is`、`SyncStats` 计数与冲突记录、`MoveWithOptions`、
  `SafeRemoveAllWithOptions`、私钥写入解析父目录符号链接、符号链接原子覆盖。

### 重新评估修订

- `CopyFile` 的 no-op 判定（源与目标相同、解析后相同）提前到打开源之前：同一
  路径不再要求读权限；TOCTOU 校验保留在打开后、复制前，源在检查与打开之间被
  替换时报错。
- `SafeRemoveAllWithOptions` 的 `AdditionalProtected` 先解析符号链接再比较：
  保护 `/tmp/alias`（指向 `/tmp/real`）时，删除 `/tmp/real/...` 同样被拒绝。
- `SyncNewFiles` 单文件同步到其自身所在目录时按 no-op 处理，不再计入
  `Skipped`。
- 上下文错误文案由 “context canceled” 改为 “context error”，避免
  `DeadlineExceeded` 被误述为取消；`errors.Is(err, context.Canceled /
  context.DeadlineExceeded)` 语义不变。
- `CopyFile` 目标目录内存在同名目录时，错误同时满足 `ErrTypeConflict` 与
  `ErrPathExist`，与 `CopyDir` 的类型冲突语义一致。
- 新增回归测试：同路径不可读源、`AdditionalProtected` 符号链接、同步到自身
  父目录、上下文超时包装、类型冲突哨兵。

### 随机化审计修订

- `overwrite=false` 的硬链接回退路径（无硬链接文件系统，如部分 FAT/SMB/
  FUSE 挂载）在目标文件模式不含读位（如 `0200`）时，会因打开临时文件失败
  而返回 `permission denied`；现在回退前临时补上 `0600`、打开后恢复原
  权限，复制本身和最终 mode 不受影响。

### P2/P3 修复（第四轮复审）

- 新增哨兵 `ErrProtectedPath`：`SafeRemoveAll` 的所有“拒绝删除”分支（系统
  目录/子树、`AdditionalProtected`、当前工作目录及其父目录、包含挂载点）统一
  用 `%w` 包装，调用方可用 `errors.Is` 区分保护拒绝与真实 I/O 错误。
- 新增哨兵 `ErrPartialMove`：`Move` 跨文件系统写入目标后删除源失败的三种
  路径（目录/文件/符号链接）统一用 `errors.Join(ErrPartialMove, err)` 包装，
  部分成功可被程序化识别。
- `SyncStats` 统计路径不再重复 `Lstat`：常规跳过分支直接复用调用方已取得的
  `os.FileInfo`，只有并发创建导致的 `EEXIST` 才补一次 `Lstat`，消除文档中
  提到的“统计可能因并发略有偏差”的常见来源。
- 文档：`doc.go`、`README.md` 补充两个新哨兵；`CHANGELOG` 记录本轮修复。
