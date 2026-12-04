//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package serializer

import (
	"os"
	"syscall"
)

// openReadFile 以 O_NONBLOCK 打开只读文件。
//
// 目标在 Stat 与 Open 之间被替换成 FIFO 时，带 O_NONBLOCK 的打开不会阻塞；
// 随后 readFile 会通过 file.Stat 拒绝非普通文件。普通文件的 O_NONBLOCK 没有
// 实际效果。
func openReadFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // #nosec G304
}
