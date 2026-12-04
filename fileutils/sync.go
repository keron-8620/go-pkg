//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SyncStats 汇报 SyncNewFiles 的实际同步结果。
type SyncStats struct {
	// Copied 是本次调用新建的普通文件与符号链接数量（不含目录）。
	Copied int
	// Skipped 是因目标已存在而跳过的条目数量（含类型冲突）。
	Skipped int
	// Conflicts 列出因源与目标同名条目类型不同而跳过的目标路径。
	// 这些条目不会被覆盖，调用方可据此决定是否需要单独处理。
	Conflicts []string
	// Dirs 是本次新建的目录数量（含本次创建的目标根目录）。
	Dirs int
}

// SyncNewFiles 同步文件或目录树，目标存在同名条目时跳过，不存在时复制。
// 这里的“存在”包括类型不同的条目：例如源是文件而目标是同名目录，或源是
// 目录而目标是同名文件/符号链接时同样跳过，不会报错，不会跟随链接，也不会
// 覆盖该条目。复制新文件使用 O_EXCL/硬链接，
// 因此并发创建的同名文件也不会被覆盖；新建符号链接同样使用排他创建，若
// 目标在检查与创建之间被并发创建则跳过，不会删除它。
// 如果本次调用新建了目标，失败时会删除该目标；目标原本存在时只保留已经
// 成功复制的条目（与 CopyDir 一致）。
//
// 返回值中的 SyncStats 汇报本次实际新建、跳过与类型冲突的条目，便于同步
// 工具统计进度。
//
// copyContents 的语义与 CopyDir 相同。源本身不能是符号链接；目标位于源
// 内部时返回 ErrDestinationInsideSource；目录层级上限与 CopyDir 相同（100
// 层，含根目录）。默认对每个新文件执行 fsync；批量同步时可用
// SyncNewFilesWithOptions + CopyOptions{NoSync: true} 跳过 fsync。
func SyncNewFiles(ctx context.Context, src, dst string, copyContents bool) (SyncStats, error) {
	return syncNewFiles(ctx, src, dst, copyContents, 0)
}

// SyncNewFilesWithOptions 与 SyncNewFiles 相同，但允许控制持久化行为。
func SyncNewFilesWithOptions(
	ctx context.Context,
	src, dst string,
	copyContents bool,
	opts CopyOptions,
) (SyncStats, error) {
	var stats SyncStats
	err := syncNewFilesOpts(ctx, src, dst, copyContents, 0, opts, &stats)
	return stats, err
}

func syncNewFiles(
	ctx context.Context,
	src, dst string,
	copyContents bool,
	depth int,
) (SyncStats, error) {
	var stats SyncStats
	err := syncNewFilesOpts(ctx, src, dst, copyContents, depth, CopyOptions{}, &stats)
	return stats, err
}

// recordSkip 统计一次“目标已存在”的跳过，并在类型不同时记录冲突路径。
// existing 是调用方已经取得的 Lstat 结果；只有并发路径（copy 返回 EEXIST）
// 拿不到它时才传 nil，由本函数补一次 Lstat，避免常规路径重复 stat。
func recordSkip(stats *SyncStats, dstPath string, srcInfo, existing os.FileInfo) {
	if stats == nil {
		return
	}
	stats.Skipped++
	if existing == nil {
		info, err := os.Lstat(dstPath)
		if err != nil {
			return
		}
		existing = info
	}
	sameKind := srcInfo.IsDir() == existing.IsDir() &&
		(srcInfo.Mode()&os.ModeSymlink != 0) == (existing.Mode()&os.ModeSymlink != 0)
	if !sameKind {
		stats.Conflicts = append(stats.Conflicts, dstPath)
	}
}

func syncNewFilesOpts(
	ctx context.Context,
	src, dst string,
	copyContents bool,
	depth int,
	opts CopyOptions,
	stats *SyncStats,
) (retErr error) {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if depth >= maxTreeDepth {
		return fmt.Errorf("sync directory depth limit exceeded %d, src=%s", maxTreeDepth, src)
	}
	if err := ValidatePath(src); err != nil {
		return fmt.Errorf("validate source path: %w", err)
	}
	if err := ValidatePath(dst); err != nil {
		return fmt.Errorf("validate destination path: %w", err)
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source path, src=%s: %w", src, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source path must not be a symlink, src=%s: %w", src, ErrSymlink)
	}

	if !srcInfo.IsDir() {
		if !srcInfo.Mode().IsRegular() {
			return fmt.Errorf("source path is not a regular file, cannot sync, src=%s, mode=%s: %w", src, srcInfo.Mode(), ErrNotRegular)
		}
		target := cleanPath(dst)
		dstInfo, statErr := os.Lstat(target)
		if statErr == nil {
			if os.SameFile(srcInfo, dstInfo) {
				return nil
			}
			if dstInfo.IsDir() {
				target = filepath.Join(target, filepath.Base(src))
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("inspect destination path, dst=%s: %w", target, statErr)
		}
		if existing, err := os.Lstat(target); err == nil {
			if os.SameFile(srcInfo, existing) {
				return nil
			}
			recordSkip(stats, target, srcInfo, existing)
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect destination file, dst_path=%s: %w", target, err)
		}
		if err := copyFileOpts(ctx, src, target, false, opts); err != nil {
			if errors.Is(err, os.ErrExist) {
				recordSkip(stats, target, srcInfo, nil)
				return nil
			}
			return err
		}
		stats.Copied++
		return nil
	}

	dst = cleanPath(dst)
	dest := dst
	if !copyContents {
		dstInfo, statErr := os.Lstat(dst)
		switch {
		case statErr == nil:
			if dstInfo.Mode()&os.ModeSymlink != 0 {
				// 已存在的符号链接属于“类型不同”的条目，按 SyncNewFiles
				// “已存在则跳过”的约定不跟随、不替换。
				recordSkip(stats, dst, srcInfo, dstInfo)
				return nil
			}
			if os.SameFile(srcInfo, dstInfo) {
				return nil
			}
			if dstInfo.IsDir() {
				dest = filepath.Join(dst, filepath.Base(src))
			}
		case !errors.Is(statErr, os.ErrNotExist):
			return fmt.Errorf("inspect destination path, dst=%s: %w", dst, statErr)
		}
	}

	if dstInfo, statErr := os.Stat(dest); statErr == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}
	if err := ensureNotWithinSource(src, dest); err != nil {
		return err
	}

	destInfo, statErr := os.Lstat(dest)
	switch {
	case statErr == nil:
		if !destInfo.IsDir() {
			// 目标已存在但类型不同（普通文件、符号链接等）：同步语义是跳过，
			// 与文件/目录条目的冲突处理保持一致。
			recordSkip(stats, dest, srcInfo, destInfo)
			return nil
		}
	case !errors.Is(statErr, os.ErrNotExist):
		return fmt.Errorf("inspect destination directory, dest=%s: %w", dest, statErr)
	}

	// 创建时先保留属主写/执行权限，复制子项后再恢复源目录权限。目录已存在
	// 时 mkdirExclusive 不会应用该权限，因此无条件附加 0700 不影响已有目录。
	mkdirPerm := srcInfo.Mode().Perm() | 0o700
	created, mkdirErr := mkdirExclusive(dest, mkdirPerm)
	if mkdirErr != nil {
		if errors.Is(mkdirErr, ErrSymlink) || errors.Is(mkdirErr, ErrPathExist) {
			// 检查与创建之间其他进程放了非同类型条目：按同步语义跳过。
			if existing, statErr := os.Lstat(dest); statErr == nil {
				recordSkip(stats, dest, srcInfo, existing)
				return nil
			}
		}
		return fmt.Errorf("create destination directory, dest=%s: %w", dest, mkdirErr)
	}
	if created {
		// 仅清理本次调用真正新建的目标；已存在目标（包括并发创建的目录）
		// 中的条目可能属于用户，不能整体删除。
		defer func() {
			if retErr != nil && filepath.Dir(dest) != dest {
				_ = os.RemoveAll(dest)
			}
		}()
		stats.Dirs++
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read source directory entries, src=%s: %w", src, err)
	}

	for _, entry := range entries {
		if err := checkContext(ctx); err != nil {
			return err
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dest, entry.Name())

		entryInfo, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat entry, entry_name=%s: %w", entry.Name(), err)
		}

		switch {
		case entryInfo.Mode()&os.ModeSymlink != 0:
			if err := copySymlinkExclusive(ctx, srcPath, dstPath, opts); err != nil {
				if errors.Is(err, os.ErrExist) {
					recordSkip(stats, dstPath, entryInfo, nil)
					continue
				}
				return fmt.Errorf("sync symlink %q: %w", entry.Name(), err)
			}
			stats.Copied++
		case entryInfo.IsDir():
			dstInfo, statErr := os.Lstat(dstPath)
			switch {
			case statErr == nil:
				if !dstInfo.IsDir() {
					// 目标同名条目类型不同（文件或符号链接）：按文档约定
					// 静默跳过，不覆盖用户数据。
					recordSkip(stats, dstPath, entryInfo, dstInfo)
					continue
				}
			case !errors.Is(statErr, os.ErrNotExist):
				return fmt.Errorf("inspect destination directory, dst_path=%s: %w", dstPath, statErr)
			}
			if err := syncNewFilesOpts(ctx, srcPath, dstPath, true, depth+1, opts, stats); err != nil {
				return fmt.Errorf("sync subdirectory %q: %w", entry.Name(), err)
			}
		case entryInfo.Mode().IsRegular():
			if existing, err := os.Lstat(dstPath); err == nil {
				recordSkip(stats, dstPath, entryInfo, existing)
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("inspect destination file, dst_path=%s: %w", dstPath, err)
			}
			if err := copyFileOpts(ctx, srcPath, dstPath, false, opts); err != nil {
				if errors.Is(err, os.ErrExist) {
					recordSkip(stats, dstPath, entryInfo, nil)
					continue
				}
				return fmt.Errorf("copy new file %q: %w", entry.Name(), err)
			}
			stats.Copied++
		default:
			return fmt.Errorf("unsupported file type, src_path=%s, mode=%s: %w", srcPath, entryInfo.Mode(), ErrNotRegular)
		}
	}

	if created {
		if err := os.Chmod(dest, srcInfo.Mode().Perm()); err != nil {
			return fmt.Errorf("restore directory permissions, dest=%s: %w", dest, err)
		}
		if err := os.Chtimes(dest, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
			return fmt.Errorf("set directory times, dest=%s: %w", dest, err)
		}
		if opts.PreserveOwner {
			if err := copyOwnership(dest, srcInfo, true); err != nil {
				return err
			}
		}
		if opts.PreserveModeBits {
			if err := applyModeBits(dest, srcInfo); err != nil {
				return err
			}
		}
	}
	return nil
}
