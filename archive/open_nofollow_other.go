//go:build !aix && !android && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package archive

import "os"

// openFileNoFollow 在不支持 O_NOFOLLOW 的平台上退化为普通打开；调用方已
// 通过 Lstat 拒绝符号链接，这里只保证代码可以跨平台编译。
func openFileNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}
