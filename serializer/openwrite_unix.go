//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package serializer

import (
	"os"
	"syscall"
)

// openWriteFile 以 O_NONBLOCK 打开可写文件，且不立即截断。
//
// create 为 false 时不会创建文件；exclusive 为 true 时与 create 一起使用
// O_EXCL，避免在“目标原本不存在”的判断之后误用并发创建的文件。目标在
// Stat 与 Open 之间被替换成 FIFO 时，带 O_NONBLOCK 的打开不会阻塞（没有
// 读者时返回 ENXIO）；随后 writeFileDirect 会通过 file.Stat 拒绝非普通文件。
// 调用方在复查 context 后才写入，并在写完后才截断。
func openWriteFile(path string, mode os.FileMode, create, exclusive bool) (*os.File, error) {
	flags := os.O_WRONLY | syscall.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	if exclusive {
		flags |= os.O_EXCL
	}

	return os.OpenFile(path, flags, mode) // #nosec G304
}
