//go:build !aix && !android && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package archive

import "os"

// openArchiveSource 在不支持 O_NONBLOCK 的平台上退化为普通打开；打开后
// 仍会用 fstat 拒绝非常规文件，但无法消除“打开 FIFO 时阻塞”的竞态。
// 这些平台本身不在支持范围内。
func openArchiveSource(name string) (*os.File, error) {
	return os.Open(name)
}
