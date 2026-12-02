//go:build aix || android || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package archive

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// openFileNoFollow 打开文件并拒绝跟随最后一段符号链接。父目录的安全性由
// createDirAllSecure / ensureNoSymlinkParents 保证。
func openFileNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	file, err := os.OpenFile(name, flag|syscall.O_NOFOLLOW, perm)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%w: %s", ErrSymlinkNotAllowed, name)
		}
		return nil, err
	}
	return file, nil
}
