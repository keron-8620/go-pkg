//go:build windows

package archive

import (
	"os"
	"syscall"
	"unsafe"
)

// platformStagingLockSupported 表示当前平台可以识别暂存目录是否正被使用。
const platformStagingLockSupported = true

const (
	lockfileExclusiveLock   = 0x00000002
	lockfileFailImmediately = 0x00000001
	errorLockViolation      = syscall.Errno(33) // ERROR_LOCK_VIOLATION
	errorInvalidFunction    = syscall.Errno(1)  // ERROR_INVALID_FUNCTION
	errorNotSupported       = syscall.Errno(50) // ERROR_NOT_SUPPORTED
)

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx = kernel32.NewProc("LockFileEx")
)

// lockStagingFile 对已打开的标记文件做非阻塞排他 LockFileEx（首字节）。
// acquired 为 false 表示锁被其他句柄持有，包含同进程的其他句柄。
func lockStagingFile(f *os.File) (acquired bool, err error) {
	var overlapped syscall.Overlapped
	r1, _, callErr := procLockFileEx.Call(
		f.Fd(),
		lockfileExclusiveLock|lockfileFailImmediately,
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if r1 != 0 {
		return true, nil
	}
	if callErr != nil {
		if errno, ok := callErr.(syscall.Errno); ok {
			switch errno {
			case errorLockViolation:
				return false, nil
			case errorInvalidFunction, errorNotSupported:
				// 与 Unix 的 ENOLCK 保持一致：锁不可用时解压降级，
				// 清理流程无法判断占用状态而拒绝自动删除。
				return false, errStagingLockUnavailable
			}
		}
		return false, callErr
	}
	return false, syscall.EINVAL
}
