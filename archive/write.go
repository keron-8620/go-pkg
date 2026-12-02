package archive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// archiveWriter 把 src 写成归档流。skip 是需要从遍历中排除的绝对路径
// （目标归档文件和临时文件）。
type archiveWriter func(w io.Writer, src string, o ArchiveOptions, skip []string) error

// compress 以“同目录临时文件 + rename”的方式生成归档：任何失败都不会在
// dst 留下半成品，也不会提前截断已存在的目标文件。
func compress(src, dst string, write archiveWriter, opts ...ArchiveOption) error {
	options, err := resolveOptions(opts...)
	if err != nil {
		return err
	}
	if err := checkContext(options.Context); err != nil {
		return err
	}
	if strings.TrimSpace(dst) == "" {
		return fmt.Errorf("%w: empty destination path", ErrInvalidPath)
	}
	if strings.IndexByte(dst, 0) >= 0 {
		return fmt.Errorf("%w: destination path contains NUL", ErrInvalidPath)
	}

	// 先确认源存在，避免源缺失时创建/清空目标文件。
	if _, err := os.Lstat(src); err != nil {
		return fmt.Errorf("archive: stat source %q: %w", src, err)
	}

	absDst, err := filepath.Abs(dst)
	if err != nil {
		return fmt.Errorf("archive: resolve destination %q: %w", dst, err)
	}
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("archive: resolve source %q: %w", src, err)
	}
	if filepath.Clean(absDst) == filepath.Clean(absSrc) {
		return fmt.Errorf("%w: destination must differ from source", ErrInvalidPath)
	}
	if info, statErr := os.Lstat(absDst); statErr == nil {
		if info.IsDir() {
			return fmt.Errorf("%w: destination is a directory: %s", ErrInvalidPath, dst)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("archive: stat destination %q: %w", dst, statErr)
	}

	parent := filepath.Dir(absDst)
	createdDirs, err := missingDirs(parent)
	if err != nil {
		return fmt.Errorf("archive: inspect destination directory %q: %w", parent, err)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("archive: create destination directory %q: %w", parent, err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return fmt.Errorf("archive: stat destination directory %q: %w", parent, err)
	}
	if !parentInfo.IsDir() {
		return fmt.Errorf("%w: destination directory is not a directory: %s", ErrInvalidPath, parent)
	}

	tmp, err := os.CreateTemp(parent, ".archive-*")
	if err != nil {
		return fmt.Errorf("archive: create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if committed {
			return
		}
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	// 位于源目录内部时，新建的空目录（以及归档自身）都不应进入归档。
	skip := append([]string{absDst, tmpName}, createdDirs...)
	if err := write(tmp, src, options, skip); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("archive: close temporary file: %w", err)
	}
	if err := os.Chmod(tmpName, options.ArchiveFileMode); err != nil {
		return fmt.Errorf("archive: chmod archive %q: %w", tmpName, err)
	}
	if err := commitFile(tmpName, absDst); err != nil {
		return err
	}
	committed = true
	return nil
}

// commitFile 用临时文件替换目标。Windows 上 rename 不能覆盖已存在文件，
// 因此失败后会删除目标并重试一次。
func commitFile(tmpName, dst string) error {
	renameErr := os.Rename(tmpName, dst)
	if renameErr == nil {
		return nil
	}
	if _, statErr := os.Lstat(dst); statErr != nil {
		return fmt.Errorf("archive: commit %q: %w", dst, renameErr)
	}
	if err := os.Remove(dst); err != nil {
		return fmt.Errorf("archive: replace %q: %w", dst, err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("archive: commit %q: %w", dst, err)
	}
	return nil
}

// missingDirs 返回 dir 自身及其祖先中尚不存在的目录，用于在压缩时把
// “为写入归档而新建的目录”从遍历中排除。
func missingDirs(dir string) ([]string, error) {
	var missing []string
	current := dir
	for {
		if _, err := os.Lstat(current); err == nil {
			return missing, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, current)
		next := filepath.Dir(current)
		if next == current {
			return missing, nil
		}
		current = next
	}
}

// commitDir 把临时目录落到最终位置。目标不存在时直接 rename；目标已存在
// 时先把旧目录改名备份，再把解压结果 rename 到位，最后把旧目录中未被
// 归档覆盖的条目合并回来。任何一步失败都会回滚到原始目标目录。
func commitDir(tempRoot, dst string) (err error) {
	dstInfo, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(tempRoot, dst); err != nil {
			return fmt.Errorf("archive: commit extraction: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("archive: stat destination %q: %w", dst, err)
	}
	if !dstInfo.IsDir() {
		return fmt.Errorf("%w: destination is not a directory: %s", ErrInvalidPath, dst)
	}

	parent := filepath.Dir(dst)
	backup, err := os.MkdirTemp(parent, ".archive-backup-*")
	if err != nil {
		return fmt.Errorf("archive: create backup directory: %w", err)
	}
	if err := os.Remove(backup); err != nil {
		return fmt.Errorf("archive: prepare backup directory: %w", err)
	}
	if err := os.Rename(dst, backup); err != nil {
		return fmt.Errorf("archive: backup destination %q: %w", dst, err)
	}
	restored := false
	defer func() {
		if restored {
			return
		}
		// 回滚：删除新目录，恢复备份。回滚本身失败时与原错误合并返回，
		// 避免目标目录处于未知状态却只报告最初的错误。
		var rollbackErr error
		if rmErr := os.RemoveAll(dst); rmErr != nil {
			rollbackErr = fmt.Errorf("remove new destination: %w", rmErr)
		}
		if renameErr := os.Rename(backup, dst); renameErr != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore backup: %w", renameErr))
		}
		if rollbackErr != nil {
			err = errors.Join(err, fmt.Errorf("archive: rollback destination %q: %w", dst, rollbackErr))
		}
	}()

	if err := os.Rename(tempRoot, dst); err != nil {
		return fmt.Errorf("archive: commit extraction: %w", err)
	}
	moves := make([]mergeMove, 0, 8)
	if err := mergeMissing(backup, dst, &moves); err != nil {
		for i := len(moves) - 1; i >= 0; i-- {
			_ = os.Rename(moves[i].to, moves[i].from)
		}
		return err
	}
	restored = true
	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf("archive: remove backup directory %q: %w", backup, err)
	}
	return nil
}

// mergeMove 记录合并过程中移动过的条目，用于失败时按相反顺序回滚。
type mergeMove struct {
	from string
	to   string
}

// mergeMissing 把旧目标目录 backupRoot 中未被新解压结果覆盖的条目合并到
// dstRoot。dstRoot 中已存在的路径优先（归档内容获胜）；只有“旧目录对
// 新文件”的类型冲突会返回 ErrDestinationConflict，与历史行为保持一致。
func mergeMissing(backupRoot, dstRoot string, moves *[]mergeMove) error {
	entries, err := os.ReadDir(backupRoot)
	if err != nil {
		return fmt.Errorf("archive: read backup directory: %w", err)
	}
	for _, entry := range entries {
		srcPath := filepath.Join(backupRoot, entry.Name())
		dstPath := filepath.Join(dstRoot, entry.Name())
		srcInfo, err := os.Lstat(srcPath)
		if err != nil {
			return fmt.Errorf("archive: stat backup entry %q: %w", srcPath, err)
		}
		dstInfo, statErr := os.Lstat(dstPath)
		if errors.Is(statErr, os.ErrNotExist) {
			if err := os.Rename(srcPath, dstPath); err != nil {
				return fmt.Errorf("archive: merge %q: %w", dstPath, err)
			}
			*moves = append(*moves, mergeMove{from: srcPath, to: dstPath})
			continue
		}
		if statErr != nil {
			return fmt.Errorf("archive: stat destination %q: %w", dstPath, statErr)
		}
		if srcInfo.IsDir() {
			if dstInfo.IsDir() {
				if err := mergeMissing(srcPath, dstPath, moves); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("%w: %s", ErrDestinationConflict, dstPath)
		}
		// 归档中的文件/链接优先于旧目标中的同名条目。
	}
	return nil
}
