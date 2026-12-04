//go:build (solaris && !illumos) || aix

package archive

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// platformStagingLockSupported 表示当前平台可以识别暂存目录是否正被使用。
// Solaris/AIX 没有 flock，但提供 POSIX 记录锁；跨进程可检测，同进程的
// 并发由 stagingMarkersInUse 表补充。
const platformStagingLockSupported = true

// lockStagingFile 对已打开的标记文件做非阻塞 POSIX 记录锁（整文件首字节）。
// acquired 为 false 表示锁被其他进程持有。调用方必须用可写描述符打开文件
// （创建路径 O_WRONLY、清理路径 O_RDWR）：POSIX 对 F_WRLCK 要求 fd 可写，
// 只读描述符会返回 EBADF 而不是"加锁失败"。
func lockStagingFile(f *os.File) (acquired bool, err error) {
	lk := syscall.Flock_t{
		Type:   syscall.F_WRLCK,
		Whence: int16(io.SeekStart),
		Start:  0,
		Len:    1,
	}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &lk); err != nil {
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
