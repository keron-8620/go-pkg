//go:build unix

// Package fileutils 提供类 Unix 系统上常用的文件与目录操作：
//
//   - 文件/目录复制、移动、删除与符号链接处理；
//   - 原子写入（临时文件 + rename）与“不存在才创建”；
//   - 私钥文件的安全读写；
//   - 路径校验与目录树信息列举。
//
// 可能长时间运行的操作（复制、同步、移动、递归删除、目录列举、流式写入）
// 接收 context.Context，并在入口与逐块/逐条目循环中响应取消：单文件复制在
// 每次读取前检查 ctx，目录复制在条目之间检查；Mkdir、Remove、GetFileInfo
// 等快速操作不再要求 ctx。复制/移动目录时，目标位于源内部会返回
// ErrDestinationInsideSource，避免无限递归。
//
// # 错误处理
//
// 错误文案为英文，底层原因通过 %w 保留（例如 *os.PathError）。调用方应使用
// errors.Is 做程序化判断，而不是解析文案。包级哨兵错误包括：
//
//	ErrPathExist               目标已存在且调用不允许覆盖
//	ErrDestinationInsideSource 目标位于源内部
//	ErrIsDirectory             路径是目录，但操作要求文件
//	ErrNotRegular              路径不是普通文件（设备、FIFO、socket 等）
//	ErrSymlink                 路径是符号链接，但操作要求真实文件/目录
//	ErrTypeConflict            源与目标同名条目的类型不同
//	ErrDirectoryNotEmpty       目录非空，无法按空目录删除
//	ErrProtectedPath           SafeRemoveAll 判定路径受保护而拒绝删除
//	ErrPartialMove             跨文件系统移动已写目标，但删除源失败
//
// 例如：
//
//	if err := CopyDir(ctx, src, dst, true); errors.Is(err, ErrTypeConflict) {
//		// 目标中存在同名但类型不同的条目
//	}
//
// SyncNewFiles 额外返回 SyncStats，汇报本次新建、跳过与类型冲突的条目。
//
// # 平台支持
//
// 本包只支持类 Unix 系统（Linux、macOS、FreeBSD 等 Go 的 unix 构建标签覆盖
// 的平台）。Windows、plan9、js/wasm 等平台没有可用实现，构建时会得到
// “build constraints exclude all Go files”错误。
//
// # 复制语义
//
// 复制默认保证文件内容、权限位（mode）与 mtime 一致；属主/属组、ACL、xattr、
// setuid/setgid/sticky 位、硬链接关系与稀疏文件默认不保留，可通过 CopyOptions
// 的 PreserveOwner / PreserveModeBits / PreserveXattrs / PreserveHardlinks /
// Sparse 按需开启。PreserveXattrs 复制普通扩展属性与 security.* 标签，但始终
// 跳过 POSIX ACL（system.posix_acl_*）。跨文件系统移动
// 采用“复制 + 删除”，若目标已写入而删除源失败，会返回错误但保留两侧文件，
// 调用方需按部分成功处理。
//
// 目标是已存在的目录时，CopyFile/CopyDir 按 cp 语义拼接源文件名；目标位置
// 本身是符号链接时，CopyFile、WriteReaderToFile 与 Move 替换链接本身，
// CopyDir 返回 ErrSymlink，均不跟随链接写入。Move 在目标链接解析后与源指向
// 同一文件时会拒绝移动（ErrDestinationInsideSource），避免跨文件系统降级
// 路径删除源后只留下悬空链接。只有本次新建的目标目录才会恢复 mode、mtime
// 与可选属主，已存在目标目录的元数据保持不变。
//
// # 安全说明
//
// 私钥读取会拒绝符号链接、检查属主与 0600 权限；属主必须等于当前有效用户，
// 因此 root 读取其他用户拥有的私钥会被拒绝。写入使用 0600 临时文件原子替换。
// SafeRemoveAll 是防止误删系统目录的最佳努力；SafeRemoveAll 与 RemoveAll 都
// 是基于路径的操作，检查与删除之间存在 TOCTOU 窗口，不构成抵御并发符号链接
// 替换的安全边界。RemoveAll 不做任何系统目录保护，调用方必须自行确认来源。
package fileutils
