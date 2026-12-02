package fileutils

import (
	"context"
	"os"
	"path/filepath"

	"emperror.dev/errors"
)

// Move 将文件或目录从源路径移动到目标路径。
//
// 目标是已存在目录时移动到该目录下；否则重命名为目标路径。只有真正的
// 跨文件系统错误才会降级为“复制 + 删除”，权限等错误会原样返回，避免把
// 失败误报成跨设备问题。降级过程使用唯一临时路径，不会删除调用方已有的
// 同名 ".tmp" 文件。
//
// 示例:
//
//	Move(context.Background(), "/tmp/src.txt", "/tmp/dst.txt") // 重命名
//	Move(context.Background(), "/tmp/src.txt", "/tmp/dir/")    // 移动到目录
//	Move(context.Background(), "/tmp/src", "/tmp/dst")         // 移动目录
func Move(ctx context.Context, src, dst string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, src); err != nil {
		return errors.WithMessage(err, "源路径校验失败")
	}
	if err := ValidatePath(ctx, dst); err != nil {
		return errors.WithMessage(err, "目标路径校验失败")
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return errors.WithMessagef(err, "获取源路径信息失败, src=%s", src)
	}

	dst = CleanPath(dst)
	dstInfo, dstErr := os.Lstat(dst)
	if dstErr == nil {
		if IsSameFile(srcInfo, dstInfo) {
			return nil
		}
		if dstInfo.IsDir() {
			dst = filepath.Join(dst, filepath.Base(src))
			if joinedInfo, joinErr := os.Lstat(dst); joinErr == nil {
				if IsSameFile(srcInfo, joinedInfo) {
					return nil
				}
			} else if !errors.Is(joinErr, os.ErrNotExist) {
				return errors.WithMessagef(joinErr, "检查目标路径失败, dst=%s", dst)
			}
		}
	} else if !errors.Is(dstErr, os.ErrNotExist) {
		return errors.WithMessagef(dstErr, "检查目标路径失败, dst=%s", dst)
	}

	if srcInfo.IsDir() {
		if err := ensureNotWithinSource(src, dst); err != nil {
			return err
		}
	} else if srcInfo.Mode()&os.ModeSymlink != 0 {
		// 防止 Move(link, target) 把链接重命名到自己的目标路径上，
		// 从而用链接覆盖并摧毁目标文件。
		if resolved, evalErr := filepath.EvalSymlinks(src); evalErr == nil && samePath(resolved, dst) {
			return errors.Errorf("源符号链接指向目标路径，拒绝移动, src=%s, dst=%s", src, dst)
		}
	}
	if err := EnsureParentDir(ctx, dst); err != nil {
		return errors.WithMessage(err, "确保目标路径父目录存在失败")
	}

	renameErr := os.Rename(src, dst)
	if renameErr == nil {
		return syncDir(filepath.Dir(dst))
	}
	// 只有真正的跨文件系统错误才降级；Windows 的 MoveFileEx 支持覆盖已存在
	// 的文件，因此不再用 “Windows 且 dstExists” 作为降级条件，避免把权限、
	// 共享冲突等错误误报成跨设备问题。
	if !isCrossDevice(renameErr) {
		return errors.WithMessagef(renameErr, "重命名失败, src=%s, dst=%s", src, dst)
	}

	parent := filepath.Dir(dst)
	if srcInfo.IsDir() {
		tempDst, err := os.MkdirTemp(parent, "."+filepath.Base(dst)+".move-*")
		if err != nil {
			return errors.WithMessagef(err, "创建移动临时目录失败, parent=%s", parent)
		}
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.RemoveAll(tempDst)
			}
		}()

		if err := CopyDir(ctx, src, tempDst, true); err != nil {
			return errors.WithMessage(err, "跨文件系统复制目录失败")
		}
		if err := os.Chmod(tempDst, srcInfo.Mode().Perm()); err != nil {
			return errors.WithMessage(err, "恢复移动目录权限失败")
		}
		if err := os.Chtimes(tempDst, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
			return errors.WithMessage(err, "恢复移动目录时间失败")
		}
		if err := replaceFile(tempDst, dst); err != nil {
			return errors.WithMessage(err, "重命名临时目录失败")
		}
		cleanup = false
		if err := RemoveAll(ctx, src); err != nil {
			return errors.WithMessage(err, "跨文件系统删除源目录失败")
		}
		return syncDir(parent)
	}

	if srcInfo.Mode()&os.ModeSymlink != 0 {
		tempHandle, err := os.CreateTemp(parent, "."+filepath.Base(dst)+".move-link-*")
		if err != nil {
			return errors.WithMessagef(err, "创建移动临时链接路径失败, parent=%s", parent)
		}
		tempDst := tempHandle.Name()
		_ = tempHandle.Close()
		_ = os.Remove(tempDst)
		defer func() { _ = os.Remove(tempDst) }()
		if err := copySymlink(ctx, src, tempDst); err != nil {
			return errors.WithMessage(err, "跨文件系统复制符号链接失败")
		}
		if err := replaceFile(tempDst, dst); err != nil {
			return errors.WithMessage(err, "重命名临时符号链接失败")
		}
		if err := Remove(ctx, src); err != nil {
			return errors.WithMessage(err, "跨文件系统删除源符号链接失败")
		}
		return syncDir(parent)
	}

	tempFile, err := os.CreateTemp(parent, "."+filepath.Base(dst)+".move-*")
	if err != nil {
		return errors.WithMessagef(err, "创建移动临时文件失败, parent=%s", parent)
	}
	tempPath := tempFile.Name()
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return errors.WithMessage(err, "关闭移动临时文件失败")
	}
	defer func() { _ = os.Remove(tempPath) }()

	if err := CopyFile(ctx, src, tempPath); err != nil {
		return errors.WithMessage(err, "跨文件系统复制文件失败")
	}
	if err := replaceFile(tempPath, dst); err != nil {
		return errors.WithMessage(err, "重命名临时文件失败")
	}
	if err := Remove(ctx, src); err != nil {
		return errors.WithMessage(err, "跨文件系统删除源文件失败")
	}
	return syncDir(parent)
}
