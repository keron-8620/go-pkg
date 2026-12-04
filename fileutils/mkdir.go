//go:build unix

package fileutils

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// mkdirExclusive 创建一层目录，并报告该目录是否由本次调用创建。
//
// 与 MkdirAll 的关键区别是使用 os.Mkdir 而非 os.MkdirAll 创建最终路径：
// 若目录在检查与创建之间被其他进程创建，os.Mkdir 返回 EEXIST，created 为
// false，调用方不会把并发创建的目录误判为“自己新建的”而在失败时整体删除。
// 父目录不存在时以 0755 创建（与 EnsureParentDir 一致）。
func mkdirExclusive(dirPath string, perm os.FileMode) (created bool, err error) {
	if err := os.MkdirAll(filepath.Dir(dirPath), 0o755); err != nil { // #nosec G301 -- 父目录权限按 API 固定为 0755
		return false, fmt.Errorf("create parent directory, dirpath=%s: %w", dirPath, err)
	}
	if err := os.Mkdir(dirPath, perm); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrExist) {
		return false, fmt.Errorf("create directory, dirpath=%s: %w", dirPath, err)
	}

	info, err := os.Lstat(dirPath)
	if err != nil {
		return false, fmt.Errorf("stat path, dirpath=%s: %w", dirPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("path exists but is a symlink, dirpath=%s: %w", dirPath, ErrSymlink)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("path exists but is not a directory, dirpath=%s: %w", dirPath, ErrPathExist)
	}
	return false, nil
}

// Mkdir 创建单个目录（不创建父目录），权限由 perm 指定。
// 目录已存在 → 返回 nil；路径存在但非目录 → 返回 ErrPathExist。
// 示例:
//
//	Mkdir("/tmp/test", 0755) // 创建 /tmp/test（父目录必须存在）
func Mkdir(dirPath string, perm os.FileMode) error {
	if err := ValidatePath(dirPath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}

	dirPath = cleanPath(dirPath)
	if err := os.Mkdir(dirPath, perm); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create directory, dirpath=%s: %w", dirPath, err)
	}

	info, err := os.Lstat(dirPath)
	if err != nil {
		return fmt.Errorf("stat path, filepath=%s: %w", dirPath, err)
	}
	if info.IsDir() {
		return nil
	}
	return fmt.Errorf("path exists but is not a directory, filepath=%s: %w", dirPath, ErrPathExist)
}

// MkdirAll 创建目录及所有必要的父目录，权限由 perm 指定。
//
// 目录已存在 → 返回 nil；路径存在但非目录 → 返回 ErrPathExist。
// 与 Mkdir 一致，MkdirAll 不跟随最终路径的符号链接：最终路径是符号链接
// （即使指向目录）也返回 ErrPathExist。需要沿符号链接创建目录时，调用方应
// 先用 filepath.EvalSymlinks 解析目标路径，或使用 EnsureParentDir（其语义
// 与 os.MkdirAll 一致，会跟随父目录路径中的符号链接）。
//
// 示例:
//
//	MkdirAll("/tmp/a/b/c", 0755) // 递归创建 a/b/c
func MkdirAll(dirPath string, perm os.FileMode) error {
	if err := ValidatePath(dirPath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}

	dirPath = cleanPath(dirPath)
	info, err := os.Lstat(dirPath)
	switch {
	case err == nil:
		if info.IsDir() {
			return nil
		}
		return fmt.Errorf("path exists but is not a directory, dirpath=%s: %w", dirPath, ErrPathExist)
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("inspect path, dirpath=%s: %w", dirPath, err)
	}

	if err := os.MkdirAll(dirPath, perm); err != nil {
		return fmt.Errorf("create directory tree, dirpath=%s: %w", dirPath, err)
	}
	// 并发场景下最终路径可能在 Lstat 之后被替换为符号链接，创建后再确认一次；
	// 该检查是尽力而为的，无法完全消除 TOCTOU。
	if info, err := os.Lstat(dirPath); err != nil {
		return fmt.Errorf("inspect path, dirpath=%s: %w", dirPath, err)
	} else if !info.IsDir() {
		return fmt.Errorf("path exists but is not a directory, dirpath=%s: %w", dirPath, ErrPathExist)
	}
	return nil
}
