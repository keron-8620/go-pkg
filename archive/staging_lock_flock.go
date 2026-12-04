//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos

package archive

import (
	"errors"
	"os"
	"syscall"
)

// platformStagingLockSupported 表示当前平台可以识别暂存目录是否正被使用。
const platformStagingLockSupported = true

// flockFn 便于测试注入“文件系统不支持锁”等错误。
var flockFn = syscall.Flock

// lockStagingFile 对已打开的标记文件做非阻塞排他 flock，防止 CleanupStaging
// 删除仍在使用的暂存目录。acquired 为 false 表示锁被其他文件描述符持有。
// 文件系统不支持锁时返回 errStagingLockUnavailable：解压降级为无锁，清理
// 流程则拒绝对该目录做自动删除。
func lockStagingFile(f *os.File) (acquired bool, err error) {
	err = flockFn(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN):
		return false, nil
	case errors.Is(err, syscall.ENOLCK) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS):
		return false, errStagingLockUnavailable
	default:
		return false, err
	}
}
