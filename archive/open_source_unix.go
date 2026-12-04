//go:build aix || android || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package archive

import (
	"os"
	"syscall"
)

// openArchiveSource 以非阻塞方式打开解压源。对普通文件 O_NONBLOCK 没有
// 影响；若源在 stat 与 open 之间被替换成 FIFO，非阻塞打开也不会挂起，
// 随后的 fstat 类型检查会拒绝它，从而关闭 TOCTOU 窗口。
func openArchiveSource(name string) (*os.File, error) {
	// #nosec G304 -- the caller validates name (Lstat/Stat + regular-file check)
	// and re-validates the opened descriptor with fstat.
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
