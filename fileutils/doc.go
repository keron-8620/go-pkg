// Package fileutils 提供常用的文件与目录操作：
//
//   - 文件/目录复制、移动、删除与符号链接处理；
//   - 原子写入（临时文件 + rename，Windows 使用 MoveFileEx）与“不存在才创建”；
//   - 私钥文件的安全读写；
//   - 路径校验与目录树信息列举。
//
// 所有接收 context.Context 的函数都会在入口检查取消；目录遍历、流式写入
// 和递归删除也会在循环中响应取消。复制/移动目录时，目标位于源内部会返回
// ErrDestinationInsideSource，避免无限递归。
//
// 平台差异：Windows 上 os.FileMode 只有 0666/0444 两种权限表示，私钥的
// 访问控制依赖 ACL；Unix 上会强制检查 0600 权限和属主。
package fileutils
