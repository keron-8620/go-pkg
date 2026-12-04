//go:build !aix && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris

package serializer

import "os"

// openReadFile 在非 Unix 平台直接打开文件；这些平台没有 O_NONBLOCK 语义，
// 但 readFile 仍会在打开前和打开后校验普通文件。
func openReadFile(path string) (*os.File, error) {
	return os.Open(path) // #nosec G304
}
