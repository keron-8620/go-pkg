//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// createExclusiveFromTemp 把已经完整落盘的 tempPath 变成 dstPath，且保证
// 目标不存在时才成功。优先使用硬链接（原子），在不支持硬链接的文件系统
// （FAT/exFAT、部分网络文件系统等）上退化为 O_EXCL 复制；退化路径仍然
// 不会覆盖已有文件，但崩溃时可能留下部分目标文件。
//
// 退化路径会显式恢复临时文件的修改时间，避免同一个 API 在“支持硬链接”
// 与“不支持硬链接”的文件系统上产生不同的元数据结果。
func createExclusiveFromTemp(ctx context.Context, tempPath, dstPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := os.Link(tempPath, dstPath); err == nil {
		return syncDir(filepath.Dir(dstPath))
	} else if errors.Is(err, os.ErrExist) {
		return errFileExists(dstPath)
	}

	src, err := os.Open(tempPath) // #nosec G304 -- tempPath 由本包创建并传入
	if err != nil {
		return fmt.Errorf("打开临时文件失败: %s: %w", tempPath, err)
	}
	defer func() { _ = src.Close() }()

	info, err := src.Stat()
	if err != nil {
		return fmt.Errorf("检查临时文件失败: %s: %w", tempPath, err)
	}
	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()) // #nosec G304 -- dstPath 由调用方指定并已通过路径校验
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errFileExists(dstPath)
		}
		return fmt.Errorf("创建目标文件失败: %s: %w", dstPath, err)
	}

	_, copyErr := io.Copy(out, ctxReader{ctx: ctx, r: src})
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("复制临时文件到目标失败: %s: %w", dstPath, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("关闭目标文件失败: %s: %w", dstPath, closeErr)
	}
	// O_EXCL 创建受 umask 影响，退化为 0600/0640 等更严格权限；显式恢复
	// temp 的权限位，保证支持/不支持硬链接的文件系统上 mode 一致。
	if err := os.Chmod(dstPath, info.Mode().Perm()); err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("恢复目标文件权限失败: %s: %w", dstPath, err)
	}
	if err := os.Chtimes(dstPath, time.Now(), info.ModTime()); err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("恢复目标文件修改时间失败: %s: %w", dstPath, err)
	}
	return syncDir(filepath.Dir(dstPath))
}
