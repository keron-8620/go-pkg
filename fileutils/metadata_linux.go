//go:build linux

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

const (
	seekData = 3 // SEEK_DATA
	seekHole = 4 // SEEK_HOLE
)

// seekFile 封装 *os.File.Seek，便于测试注入“文件系统不支持 SEEK_DATA”
// 或 seek 失败的场景。
var seekFile = func(f *os.File, offset int64, whence int) (int64, error) {
	return f.Seek(offset, whence)
}

// copyFileSparse 使用 SEEK_DATA/SEEK_HOLE 复制稀疏文件，保留空洞。
// 返回 false 表示当前文件系统不支持，调用方应回退到普通复制。
func copyFileSparse(ctx context.Context, dst, src *os.File) (bool, error) {
	info, err := src.Stat()
	if err != nil {
		return false, fmt.Errorf("stat sparse source: %w", err)
	}
	size := info.Size()
	// 先探测是否支持 SEEK_DATA；EINVAL/ENOTSUP 表示不支持。
	if _, err := seekFile(src, 0, seekData); err != nil {
		if errors.Is(err, syscall.ENXIO) {
			// 全是空洞。
			return true, dst.Truncate(size)
		}
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) {
			return false, nil
		}
		return false, fmt.Errorf("probe sparse support: %w", err)
	}
	if _, err := seekFile(src, 0, io.SeekStart); err != nil {
		return false, fmt.Errorf("rewind sparse source: %w", err)
	}
	offset := int64(0)
	for offset < size {
		dataOff, err := seekFile(src, offset, seekData)
		if errors.Is(err, syscall.ENXIO) {
			break
		}
		if err != nil {
			return false, fmt.Errorf("seek data: %w", err)
		}
		holeOff, err := seekFile(src, dataOff, seekHole)
		if err != nil {
			return false, fmt.Errorf("seek hole: %w", err)
		}
		if holeOff > size {
			holeOff = size
		}
		if _, err := seekFile(src, dataOff, io.SeekStart); err != nil {
			return false, fmt.Errorf("seek sparse source: %w", err)
		}
		if _, err := dst.Seek(dataOff, io.SeekStart); err != nil {
			return false, fmt.Errorf("seek sparse destination: %w", err)
		}
		if _, err := io.CopyN(dst, ctxReader{ctx: ctx, r: src}, holeOff-dataOff); err != nil {
			return false, fmt.Errorf("copy sparse data: %w", err)
		}
		offset = holeOff
	}
	if err := dst.Truncate(size); err != nil {
		return false, fmt.Errorf("truncate sparse destination: %w", err)
	}
	return true, nil
}

// copyFileXattrs 复制源文件路径上的扩展属性到目标路径。
// 文件系统不支持 xattr 或调用方无权限时尽力而为：跳过对应错误。
func copyFileXattrs(src, dst string) error {
	names, err := listXattrNames(src)
	if err != nil {
		if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
			return nil
		}
		return fmt.Errorf("list xattrs, src=%s: %w", src, err)
	}
	for _, name := range names {
		if isACLXattr(name) {
			// POSIX ACL 与公开文档“ACL 不保留”保持一致；security.*
			// （SELinux/AppArmor 等）仍作为普通 xattr 复制。
			continue
		}
		data, err := getXattr(src, name)
		if err != nil {
			if errors.Is(err, syscall.ENODATA) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
				continue
			}
			return fmt.Errorf("get xattr %q, src=%s: %w", name, src, err)
		}
		if err := syscall.Setxattr(dst, name, data, 0); err != nil {
			if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) ||
				errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
				continue
			}
			return fmt.Errorf("set xattr %q, dst=%s: %w", name, dst, err)
		}
	}
	return nil
}

// isACLXattr 报告 xattr 名称是否为 POSIX ACL 命名空间成员。
func isACLXattr(name string) bool {
	return name == "system.posix_acl_access" || name == "system.posix_acl_default"
}

func listXattrNames(path string) ([]string, error) {
	size, err := syscall.Listxattr(path, nil)
	if err != nil {
		return nil, err
	}
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	n, err := syscall.Listxattr(path, buf)
	if err != nil {
		return nil, err
	}
	var names []string
	start := 0
	for i := 0; i < n; i++ {
		if buf[i] == 0 {
			if i > start {
				names = append(names, string(buf[start:i]))
			}
			start = i + 1
		}
	}
	return names, nil
}

func getXattr(path, name string) ([]byte, error) {
	size, err := syscall.Getxattr(path, name, nil)
	if err != nil {
		return nil, err
	}
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	n, err := syscall.Getxattr(path, name, buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}
