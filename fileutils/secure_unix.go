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
	// final-component symlink race.
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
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
	f, err := os.Open(dir) // #nosec G304 -- dir 由调用方校验/本包创建
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) {
		return err
	}
	return nil
}
