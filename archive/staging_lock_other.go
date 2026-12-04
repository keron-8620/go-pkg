//go:build !linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !illumos && !windows && !solaris && !aix

package archive

import "os"

// platformStagingLockSupported 表示当前平台无法识别暂存目录是否正被使用。
const platformStagingLockSupported = false

// lockStagingFile 在没有可用文件锁的平台上（如 plan9、js/wasm）没有锁可加：
// 解压可以继续，清理流程改用 mtime 租约（见 CleanupStaging），不会因此
// 拒绝删除。
func lockStagingFile(*os.File) (acquired bool, err error) {
	return true, nil
}
