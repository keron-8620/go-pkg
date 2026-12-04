//go:build unix

package fileutils

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func openPrivateKey(path string) (*os.File, error) {
	// #nosec G304 -- caller-validated private key path; O_NOFOLLOW closes the
	// final-component symlink race, and O_NONBLOCK prevents a FIFO swapped in
	// between Lstat and Open from blocking the caller indefinitely.
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func checkPrivateKeyOwner(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	// #nosec G115 -- Linux uid_t is uint32 and Geteuid never exceeds it.
	if stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("private key file has wrong owner (uid=%d, expected %d)", stat.Uid, os.Geteuid())
	}
	return nil
}

func checkPrivateKeyPermissions(info os.FileInfo) error {
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("private key file permissions too permissive (%04o), require 0600 or stricter: %s", perm, info.Name())
	}
	return nil
}

func tightenPrivateKeyDir(dir string) error {
	return os.Chmod(dir, 0o700) // #nosec G302 -- 目录需要 0700（属主进入权限）
}

func syncDir(dir string) error {
	return syncDirWith(dir, func(f *os.File) error { return f.Sync() })
}

// syncDirWith 是 syncDir 的可测试内核：syncFn 通常为目录 fsync。测试用它注入
// EINVAL 等错误，锁定与 serializer/syncDirWith 相同的契约——EINVAL 表示文件
// 系统不支持目录 fsync，应视为成功；其余错误上抛。
func syncDirWith(dir string, syncFn func(*os.File) error) error {
	f, err := os.Open(dir) // #nosec G304 -- dir 由调用方校验/本包创建
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syncFn(f); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}
