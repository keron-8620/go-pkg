package fileutils

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"emperror.dev/errors"
)

// createExclusiveFromTemp 把已经完整落盘的 tempPath 变成 dstPath，且保证
// 目标不存在时才成功。优先使用硬链接（原子），在不支持硬链接的
// 平台/文件系统（plan9、FAT/exFAT 等）上退化为 O_EXCL 复制；退化路径
// 仍然不会覆盖已有文件，但崩溃时可能留下部分目标文件。
func createExclusiveFromTemp(ctx context.Context, tempPath, dstPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := os.Link(tempPath, dstPath); err == nil {
		return syncDir(filepath.Dir(dstPath))
	} else if errors.Is(err, os.ErrExist) {
		return errors.WithMessagef(os.ErrExist, "文件已存在: %s", dstPath)
	}

	src, err := os.Open(tempPath)
	if err != nil {
		return errors.WithMessagef(err, "打开临时文件失败: %s", tempPath)
	}
	defer func() { _ = src.Close() }()

	info, err := src.Stat()
	if err != nil {
		return errors.WithMessagef(err, "检查临时文件失败: %s", tempPath)
	}
	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.WithMessagef(os.ErrExist, "文件已存在: %s", dstPath)
		}
		return errors.WithMessagef(err, "创建目标文件失败: %s", dstPath)
	}

	_, copyErr := io.Copy(out, ctxReader{ctx: ctx, r: src})
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return errors.WithMessagef(copyErr, "复制临时文件到目标失败: %s", dstPath)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return errors.WithMessagef(closeErr, "关闭目标文件失败: %s", dstPath)
	}
	return syncDir(filepath.Dir(dstPath))
}
