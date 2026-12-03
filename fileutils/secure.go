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

// WritePrivateKeyFile 原子写入私钥，文件权限固定为 0600。通过同目录临时文件
// 重命名完成替换，因此不会跟随目标位置的符号链接，也不会留下写了一半的私钥。
//
// 在 Unix 上：
//   - 如果本次调用创建了所在目录，目录权限为 0700；
//   - 已存在的目录保持原有权限不变（静默修改 cwd、/tmp、/home 等共享目录
//     既意外又危险）；
//   - 目录本身是符号链接时拒绝写入，避免把私钥写进攻击者控制的链接目标。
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
	dirCreated, err := ensurePrivateKeyDir(dir)
	if err != nil {
		return err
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
			return false, fmt.Errorf("检查私钥目录失败: %w", statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("私钥目录不能是符号链接: %s", dir)
		}
		if !info.IsDir() {
			return false, fmt.Errorf("私钥目录路径不是目录: %s", dir)
		}
		return false, nil
	case errors.Is(err, os.ErrNotExist):
		// 父目录不存在，递归创建；0700 受 umask 限制只会更严格。
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false, fmt.Errorf("创建私钥目录失败: %w", err)
		}
		return false, nil
	default:
		return false, fmt.Errorf("创建私钥目录失败: %w", err)
	}
}
