//go:build unix

package fileutils

// CopyOptions 控制复制 / 同步 / 移动的行为。
//
// 零值保持默认语义：临时文件与目标所在目录都会 fsync，确保函数返回成功时
// 数据已经写入磁盘；不额外保留属主、xattr、setuid/setgid/sticky 位与硬链接
// 关系。所有保留项默认关闭，需要时显式开启。
type CopyOptions struct {
	// NoSync 为 true 时跳过临时文件与目标目录的 fsync。
	//
	// 批量复制大量小文件时可显著提升吞吐（每次 fsync 都是一次磁盘屏障），
	// 但崩溃或断电后可能丢失最近写入的数据。rename 仍然保证目标文件不会
	// 出现“写了一半”的状态。
	NoSync bool

	// PreserveOwner 为 true 时尝试把源文件的属主/属组复制到目标。
	//
	// 普通用户通常只能把自己拥有的文件 chown 给自己，因此需要 root（或
	// CAP_CHOWN）才能保留其他用户的文件。失败时返回错误而不是静默忽略。
	PreserveOwner bool

	// PreserveXattrs 为 true 时尝试复制扩展属性。
	//
	// 目前仅在 Linux 上实现；其他 Unix 平台会静默跳过（不报错）。目标文件
	// 系统不支持 xattr 时同样跳过。需要复制的 xattr 包含 security.* 时通常
	// 需要 root 权限。
	PreserveXattrs bool

	// PreserveHardlinks 为 true 时在同一棵目录树内保留硬链接关系：多个
	// 指向同一 inode 的源文件在目标端也共享一个 inode。仅在 CopyDir /
	// CopyDirWithOptions 中生效；单个 CopyFile 不建立跨树链接。
	PreserveHardlinks bool

	// PreserveModeBits 为 true 时除权限位外还保留 setuid/setgid/sticky 位。
	// 保留 setuid/setgid 通常需要 root；失败时返回错误。
	PreserveModeBits bool

	// Sparse 为 true 时在 Linux 上尝试用 SEEK_DATA/SEEK_HOLE 复制稀疏文件，
	// 使目标文件保持稀疏；文件系统不支持时自动回退到普通复制。其他平台
	// 忽略该选项。
	Sparse bool
}
