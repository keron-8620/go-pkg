// Package archive 提供 zip 与 tar.gz 归档的压缩、解压与结构校验。
//
// # 安全模型
//
// 本包把归档内容视为不可信输入：
//
//   - 解压时所有条目路径先做统一归一化（反斜杠转斜杠、path.Clean），任何
//     绝对路径、盘符、".." 分量（包括 "a/../b" 这种清理后仍位于根内的
//     写法）或 NUL 都会返回错误，不会写到目标目录之外。Windows 上还会
//     拒绝内嵌冒号（NTFS 备用数据流）、尾随点/空格和设备名（CON、NUL、
//     COM1 等）。
//   - 解压前所有父目录都用 Lstat 逐段校验，已存在的符号链接会被拒绝；最终
//     文件以 O_NOFOLLOW（Unix）创建，避免被预置的符号链接带出目标目录。
//     校验与创建之间仍存在极小的 TOCTOU 窗口，因此目标目录应只允许可信
//     用户写入。
//   - 归档内的符号链接默认保留，但其目标必须解析到目标目录内部，否则返回
//     ErrSymlinkEscapesRoot。可用 SymlinkSkip 或 SymlinkError 关闭该行为；
//     压缩时可用 RejectEscapingSymlinks 拒绝指向归档外部的链接。
//   - 解压先写入目标同级的临时目录，全部成功后才提交；目标不存在时直接
//     rename，目标已存在时先备份旧目录，提交成功后再合并旧目录中未被归档
//     覆盖的条目。任何一步失败都会回滚，目标目录保持原样。zip 的条目大小
//     与 tar.gz 的 gzip CRC 都会被校验；tar 结束标记之后的数据只允许
//     1 MiB 以内的填充，追加的 gzip member 会被忽略。
//   - 提交时归档内容优先：归档中的目录会替换目标里的同名普通文件；只有
//     目标中已有目录与归档中同名普通文件冲突时才返回 ErrDestinationConflict。
//     回滚只覆盖进程内的错误：整个流程不做 fsync，崩溃、断电以及 Windows
//     上“先删除再改名”的替换窗口不在原子性保证之内。
//   - 硬链接在全部条目处理完之后解析，因此支持链接先于目标出现的 tar；
//     目标条目缺失或被过滤器跳过时返回 ErrMissingHardlinkTarget，并使整个
//     解压失败，避免静默丢数据。
//   - 空归档（或全部条目都被过滤器跳过的归档）解压成功，并创建空的目标
//     目录；可用 ValidateSingleDir 提前识别空归档。
//   - 压缩同样先写临时文件再原子替换，失败不会破坏已存在的归档。
//
// # 默认值
//
// 默认限制由 DefaultOptions 提供：单文件 100 MiB、最多 10000 个条目（目录
// 与链接也计入）、解压总量 1 GiB、最大路径深度 100、解压目录 0750、解压
// 文件 0600、归档文件 0600。字段为 0 表示不限制，负值选项会返回
// ErrInvalidOption；可在 DefaultOptions 的基础上用 WithOptions 统一修改。
// 结构校验（ValidateSingleDir 系列）同样受 MaxFiles、MaxFileSize、
// MaxTotalSize 与 Context 约束。
//
// # 过滤器
//
// ExcludePatterns 与 IncludeOnly 使用 path.Match 语法：不含 "/" 的模式匹配
// 条目基本名，含 "/" 的模式匹配完整归档路径。解压时被排除目录的整棵子树都
// 会被跳过。AllowedExtensions 是大小写不敏感的扩展名白名单，如 ".go"。
//
// # 未还原的元数据
//
// 出于安全考虑，解压不还原归档中的属主、时间戳与 setuid/setgid 位，只保留
// 普通权限位；需要可执行权限时使用 PreserveExecutable。
package archive
