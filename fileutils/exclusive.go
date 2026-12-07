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
	return createExclusiveFromTempOpts(ctx, tempPath, dstPath, CopyOptions{})
}

func createExclusiveFromTempOpts(
	ctx context.Context,
	tempPath, dstPath string,
	opts CopyOptions,
) error {
	return createExclusiveFromTempOptsSynced(ctx, tempPath, dstPath, opts, true)
}

// createExclusiveFromTempOptsNoSyncDir 与 createExclusiveFromTempOpts 行为
// 相同，但不在此处同步父目录；调用方会在应用元数据后自行 syncDir，使
// 不覆盖路径与覆盖路径都遵循“应用元数据 → 同步父目录”的顺序。
func createExclusiveFromTempOptsNoSyncDir(
	ctx context.Context,
	tempPath, dstPath string,
	opts CopyOptions,
) error {
	return createExclusiveFromTempOptsSynced(ctx, tempPath, dstPath, opts, false)
}

func createExclusiveFromTempOptsSynced(
	ctx context.Context,
	tempPath, dstPath string,
	opts CopyOptions,
	syncParent bool,
) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := os.Link(tempPath, dstPath); err == nil {
		if opts.NoSync || !syncParent {
			return nil
		}
		return syncDir(filepath.Dir(dstPath))
	} else if errors.Is(err, os.ErrExist) {
		return errFileExists(dstPath)
	}

	info, err := os.Stat(tempPath)
	if err != nil {
		return fmt.Errorf("stat temporary file: %s: %w", tempPath, err)
	}
	// 回退路径需要读取临时文件；目标权限可能不含读位（例如 0200），
	// 先临时补上 0600，打开后再恢复，保证原始权限最终落到目标。
	perm := info.Mode().Perm()
	if perm&0o400 == 0 {
		if err := os.Chmod(tempPath, perm|0o600); err != nil {
			return fmt.Errorf("loosen temporary file permissions: %s: %w", tempPath, err)
		}
		defer func() { _ = os.Chmod(tempPath, perm) }()
	}

	src, err := os.Open(tempPath) // #nosec G304 -- tempPath 由本包创建并传入
	if err != nil {
		return fmt.Errorf("open temporary file: %s: %w", tempPath, err)
	}
	defer func() { _ = src.Close() }()
	out, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()) // #nosec G304 -- dstPath 由调用方指定并已通过路径校验
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errFileExists(dstPath)
		}
		return fmt.Errorf("create destination file: %s: %w", dstPath, err)
	}

	_, copyErr := io.Copy(out, ctxReader{ctx: ctx, r: src})
	if copyErr == nil && !opts.NoSync {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("copy temporary file to destination: %s: %w", dstPath, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("close destination file: %s: %w", dstPath, closeErr)
	}
	// O_EXCL 创建受 umask 影响，退化为 0600/0640 等更严格权限；显式恢复
	// temp 的权限位，保证支持/不支持硬链接的文件系统上 mode 一致。
	if err := os.Chmod(dstPath, info.Mode().Perm()); err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("restore destination file permissions: %s: %w", dstPath, err)
	}
	if err := os.Chtimes(dstPath, time.Now(), info.ModTime()); err != nil {
		_ = os.Remove(dstPath)
		return fmt.Errorf("restore destination file mtime: %s: %w", dstPath, err)
	}
	if opts.NoSync || !syncParent {
		return nil
	}
	return syncDir(filepath.Dir(dstPath))
}
