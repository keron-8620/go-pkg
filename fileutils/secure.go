//go:build unix

package fileutils

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// maxPrivateKeyBytes 限制私钥读取大小。RSA-8192 的 PEM 私钥远小于该上限；
// 超过通常意味着路径写错或存在资源耗尽攻击。
const maxPrivateKeyBytes = 1 << 20

// ReadPrivateKeyFile 读取私钥文件，并执行加载长期凭据所需的卫生检查：
//
//   - 路径必须解析为普通文件，不能是符号链接；
//   - 在 Unix 上，group/other 权限必须为空（0600 或更严格），且文件属主
//     必须是当前有效用户；
//   - 打开后的文件必须与检查时是同一个 inode，避免检查与读取之间被替换。
//
// Unix 上以 O_NOFOLLOW 打开，Lstat 之后被换成符号链接也无法跟随。
// 调用方仍负责解析返回的 PEM/DER 内容。
func ReadPrivateKeyFile(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("private key path cannot be empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve private key path: %w", err)
	}
	inspected, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("read private key file: %w", err)
	}
	if inspected.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("private key file must not be a symlink: %s: %w", abs, ErrSymlink)
	}
	if !inspected.Mode().IsRegular() {
		return nil, fmt.Errorf("private key path must be a regular file: %s: %w", abs, ErrNotRegular)
	}
	if err := checkPrivateKeyOwner(inspected); err != nil {
		return nil, err
	}
	if err := checkPrivateKeyPermissions(inspected); err != nil {
		return nil, err
	}
	if inspected.Size() > maxPrivateKeyBytes {
		return nil, fmt.Errorf("private key file too large (%d bytes): %s", inspected.Size(), abs)
	}

	f, err := openPrivateKey(abs)
	if err != nil {
		return nil, fmt.Errorf("open private key file: %w", err)
	}
	defer func() { _ = f.Close() }()

	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat private key file: %w", err)
	}
	if !os.SameFile(inspected, opened) {
		return nil, fmt.Errorf("private key file was replaced during inspection: %s", abs)
	}
	if err := checkPrivateKeyPermissions(opened); err != nil {
		return nil, err
	}

	data, err := io.ReadAll(io.LimitReader(f, maxPrivateKeyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read private key contents: %w", err)
	}
	if len(data) > maxPrivateKeyBytes {
		return nil, fmt.Errorf("private key file too large (exceeds %d bytes): %s", maxPrivateKeyBytes, abs)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("private key file is empty: %s", abs)
	}
	return data, nil
}

// WritePrivateKeyFile 原子写入私钥，文件权限固定为 0600。通过同目录临时文件
// 重命名完成替换，因此不会跟随目标位置的符号链接，也不会留下写了一半的私钥。
//
// 在 Unix 上：
//   - 如果本次调用创建了所在目录，目录权限为 0700；
//   - 已存在的目录保持原有权限不变（静默修改 cwd、/tmp、/home 等共享目录
//     既意外又危险）；
//   - 目录本身是符号链接时拒绝写入；父路径中的符号链接会被解析，写入落在
//     解析后的真实目录中。
func WritePrivateKeyFile(path string, data []byte) error {
	if path == "" {
		return fmt.Errorf("private key path cannot be empty")
	}
	if len(data) == 0 {
		return fmt.Errorf("private key content cannot be empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve private key path: %w", err)
	}
	dir := filepath.Dir(abs)
	dirCreated, err := ensurePrivateKeyDir(dir)
	if err != nil {
		return err
	}
	if dirCreated {
		if err := tightenPrivateKeyDir(dir); err != nil {
			return fmt.Errorf("tighten private key directory permissions: %w", err)
		}
	}

	// 解析父路径中的符号链接：如果 dir 通过链接指向别处，写入必须落在解析后
	// 的真实目录，否则 replaceFile 与 syncDir 会作用在不同路径上。
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve private key directory: %w", err)
	}
	dest := filepath.Join(realDir, filepath.Base(abs))

	tmp, err := os.CreateTemp(realDir, ".private-key-*")
	if err != nil {
		return fmt.Errorf("create temporary private key file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set private key permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write private key: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsync private key file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close private key file: %w", err)
	}
	if err := replaceFile(tmpName, dest); err != nil {
		return fmt.Errorf("replace private key file: %w", err)
	}
	if err := syncDir(realDir); err != nil {
		return fmt.Errorf("fsync private key directory: %w", err)
	}
	return nil
}

// ensurePrivateKeyDir 确保私钥目录存在，并返回目录是否由本次调用创建。
//
// 这里刻意先尝试 os.Mkdir 而不是 Lstat + MkdirAll：后者在并发创建目录时
// 会把“别人刚建好的目录”误判为本次创建，从而对其执行 chmod。Mkdir 成功
// 才说明目录由本次调用创建；返回 EEXIST 时只重新确认类型，绝不修改权限。
//
// 父目录不存在时 Mkdir 返回 ENOENT，此时交给 MkdirAll 递归创建；权限 0700
// 只会被 umask 收紧、不会被放宽，因此无需再 chmod。
func ensurePrivateKeyDir(dir string) (bool, error) {
	err := os.Mkdir(dir, 0o700)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrExist):
		// 并发创建：仅确认类型，保持已存在目录的权限不变。
		info, statErr := os.Lstat(dir)
		if statErr != nil {
			return false, fmt.Errorf("inspect private key directory: %w", statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("private key directory must not be a symlink: %s", dir)
		}
		if !info.IsDir() {
			return false, fmt.Errorf("private key directory path is not a directory: %s", dir)
		}
		return false, nil
	case errors.Is(err, os.ErrNotExist):
		// 父目录不存在，递归创建；0700 受 umask 限制只会更严格。
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false, fmt.Errorf("create private key directory: %w", err)
		}
		return false, nil
	default:
		return false, fmt.Errorf("create private key directory: %w", err)
	}
}
