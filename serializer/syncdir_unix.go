//go:build !windows

package serializer

import (
	"errors"
	"os"
	"syscall"
)

// syncDir 尽力同步目录项：文件系统不支持目录 fsync 时（EINVAL）视为成功，
// 避免把已经完成的 rename 误报为失败；其余错误返回给调用方。
func syncDir(dir string) error {
	return syncDirWith(dir, func(f *os.File) error { return f.Sync() })
}

// syncDirWith 是 syncDir 的可测试内核：syncFn 通常为目录 fsync。测试用它注入
// EINVAL 等错误，锁定与 fileutils/syncDirWith 相同的契约——EINVAL 表示文件
// 系统不支持目录 fsync，应视为成功；其余错误上抛。
func syncDirWith(dir string, syncFn func(*os.File) error) error {
	// #nosec G304 -- dir is the parent directory of a file just written by the
	// caller; it is intentionally path-based and only used for fsync.
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	if err := syncFn(file); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}
