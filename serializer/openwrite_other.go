//go:build !aix && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !solaris

package serializer

import "os"

// openWriteFile 在非 Unix 平台直接打开可写文件，且不立即截断；这些平台没有
// O_NONBLOCK 语义，但 writeFileDirect 仍会在打开前和打开后校验普通文件。
// create/exclusive 的语义与 Unix 版本一致。
func openWriteFile(path string, mode os.FileMode, create, exclusive bool) (*os.File, error) {
	flags := os.O_WRONLY
	if create {
		flags |= os.O_CREATE
	}
	if exclusive {
		flags |= os.O_EXCL
	}

	return os.OpenFile(path, flags, mode) // #nosec G304
}
