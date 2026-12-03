//go:build unix

// Package fileutils 提供类 Unix 系统上常用的文件与目录操作：
//
//   - 文件/目录复制、移动、删除与符号链接处理；
//   - 原子写入（临时文件 + rename）与“不存在才创建”；
//   - 私钥文件的安全读写；
//   - 路径校验与目录树信息列举。
//
// 所有接收 context.Context 的函数都会在入口检查取消；目录遍历、流式写入
// 和递归删除也会在循环中响应取消。复制/移动目录时，目标位于源内部会返回
// ErrDestinationInsideSource，避免无限递归。
//
// # 平台支持
//
// 本包只支持类 Unix 系统（Linux、macOS、FreeBSD 等 Go 的 unix 构建标签覆盖
// 的平台）。Windows、plan9、js/wasm 等平台没有可用实现，构建时会得到
// “build constraints exclude all Go files”错误。
//
// # 复制语义
//
// 复制保证文件内容、权限位（mode）与 mtime 一致；属主/属组、ACL、xattr、
// setuid/setgid/sticky 位、硬链接关系与稀疏文件不会被保留。跨文件系统移动
// 采用“复制 + 删除”，若目标已写入而删除源失败，会返回错误但保留两侧文件，
// 调用方需按部分成功处理。
//
// # 安全说明
//
// 私钥读取会拒绝符号链接、检查属主与 0600 权限；写入使用 0600 临时文件
// 原子替换。SafeRemoveAll 是防止误删系统目录的最佳努力，检查与删除之间
// 仍存在 TOCTOU 窗口，不构成抵御并发符号链接替换的安全边界。
package fileutils
