package fileutils

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// maxPrivateKeyBytes bounds private key reads. RSA-8192 PEM keys are far below
// this limit; anything larger is either a mistake or a resource-exhaustion
// attempt.
const maxPrivateKeyBytes = 1 << 20

// ReadPrivateKeyFile reads a private key file with the hygiene checks required
// by callers that load long-lived credentials:
//
//   - the path must resolve to a regular file, not a symlink;
//   - on Unix, group/other permissions must be empty (0600 or stricter) and the
//     file must be owned by the current effective user; on Windows ACLs are the
//     authority and the Unix mode bits are not meaningful;
//   - the opened file must be the same inode that was inspected (no swap race).
//
// O_NOFOLLOW is used on Unix so a symlink swapped in after Lstat cannot be
// followed. The caller remains responsible for parsing the returned PEM/DER.
func ReadPrivateKeyFile(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("私钥路径不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("解析私钥路径失败: %w", err)
	}
	inspected, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("读取私钥文件失败: %w", err)
	}
	if inspected.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("私钥文件不能是符号链接: %s", abs)
	}
	if !inspected.Mode().IsRegular() {
		return nil, fmt.Errorf("私钥路径必须是普通文件: %s", abs)
	}
	if err := checkPrivateKeyOwner(inspected); err != nil {
		return nil, err
	}
	if err := checkPrivateKeyPermissions(inspected); err != nil {
		return nil, err
	}
	if inspected.Size() > maxPrivateKeyBytes {
		return nil, fmt.Errorf("私钥文件过大（%d 字节）: %s", inspected.Size(), abs)
	}

	f, err := openPrivateKey(abs)
	if err != nil {
		return nil, fmt.Errorf("打开私钥文件失败: %w", err)
	}
	defer func() { _ = f.Close() }()

	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("检查私钥文件失败: %w", err)
	}
	if !os.SameFile(inspected, opened) {
		return nil, fmt.Errorf("私钥文件在检查期间被替换: %s", abs)
	}
	if err := checkPrivateKeyPermissions(opened); err != nil {
		return nil, err
	}

	data, err := io.ReadAll(io.LimitReader(f, maxPrivateKeyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取私钥内容失败: %w", err)
	}
	if len(data) > maxPrivateKeyBytes {
		return nil, fmt.Errorf("私钥文件过大（超过 %d 字节）: %s", maxPrivateKeyBytes, abs)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("私钥文件为空: %s", abs)
	}
	return data, nil
}

// WritePrivateKeyFile atomically writes a private key with mode 0600. Renaming
// a freshly created temp file replaces a symlink at the destination instead of
// following it, and never leaves a partially written key behind. On Unix, if
// this call creates the containing directory it is created with mode 0700;
// an existing directory is left unchanged, because silently changing a shared
// directory (cwd, /tmp, /home, ...) would be surprising and unsafe. A symlinked
// containing directory is rejected so the caller does not accidentally write
// the key through an attacker-controlled link. On Windows ACLs are left to the
// caller/OS.
func WritePrivateKeyFile(path string, data []byte) error {
	if path == "" {
		return fmt.Errorf("私钥路径不能为空")
	}
	if len(data) == 0 {
		return fmt.Errorf("私钥内容不能为空")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("解析私钥路径失败: %w", err)
	}
	dir := filepath.Dir(abs)
	dirCreated := false
	dirInfo, statErr := os.Lstat(dir)
	if statErr != nil {
		if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("检查私钥目录失败: %w", statErr)
		}
		dirCreated = true
	} else if dirInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("私钥目录不能是符号链接: %s", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建私钥目录失败: %w", err)
	}
	if dirCreated {
		if err := tightenPrivateKeyDir(dir); err != nil {
			return fmt.Errorf("收紧私钥目录权限失败: %w", err)
		}
	}

	tmp, err := os.CreateTemp(dir, ".private-key-*")
	if err != nil {
		return fmt.Errorf("创建临时私钥文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置私钥权限失败: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入私钥失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步私钥文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭私钥文件失败: %w", err)
	}
	if err := replaceFile(tmpName, abs); err != nil {
		return fmt.Errorf("替换私钥文件失败: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("同步私钥目录失败: %w", err)
	}
	return nil
}
