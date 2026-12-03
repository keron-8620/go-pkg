//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// Mkdir 创建单个目录（不创建父目录），权限由 perm 指定。
// 目录已存在 → 返回 nil；路径存在但非目录 → 返回 ErrPathExist。
// 示例:
//
//	Mkdir(context.Background(), "/tmp/test", 0755) // 创建 /tmp/test（父目录必须存在）
func Mkdir(ctx context.Context, dirPath string, perm os.FileMode) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, dirPath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}

	dirPath = cleanPath(dirPath)
	if err := os.Mkdir(dirPath, perm); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("创建单个目录失败, dirpath=%s: %w", dirPath, err)
	}

	info, err := os.Lstat(dirPath)
	if err != nil {
		return fmt.Errorf("获取路径信息失败, filepath=%s: %w", dirPath, err)
	}
	if info.IsDir() {
		return nil
	}
	return fmt.Errorf("路径已存在但不是目录, filepath=%s: %w", dirPath, ErrPathExist)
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
//	MkdirAll(context.Background(), "/tmp/a/b/c", 0755) // 递归创建 a/b/c
func MkdirAll(ctx context.Context, dirPath string, perm os.FileMode) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, dirPath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}

	dirPath = cleanPath(dirPath)
	info, err := os.Lstat(dirPath)
	switch {
	case err == nil:
		if info.IsDir() {
			return nil
		}
		return fmt.Errorf("路径已存在但不是目录, dirpath=%s: %w", dirPath, ErrPathExist)
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("检查路径失败, dirpath=%s: %w", dirPath, err)
	}

	if err := os.MkdirAll(dirPath, perm); err != nil {
		return fmt.Errorf("创建目录树失败, dirpath=%s: %w", dirPath, err)
	}
	// 并发场景下最终路径可能在 Lstat 之后被替换为符号链接，创建后再确认一次；
	// 该检查是尽力而为的，无法完全消除 TOCTOU。
	if info, err := os.Lstat(dirPath); err != nil {
		return fmt.Errorf("检查路径失败, dirpath=%s: %w", dirPath, err)
	} else if !info.IsDir() {
		return fmt.Errorf("路径已存在但不是目录, dirpath=%s: %w", dirPath, ErrPathExist)
	}
	return nil
}
