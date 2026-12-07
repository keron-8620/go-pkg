package archive

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	// #nosec G301 -- 0755 is intentional: extraction targets are user-facing
	// directories and the destination permissions are preserved from the archive.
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

// commitFile 用临时文件替换目标。
//
// 先尝试直接 rename（Unix 上原子覆盖）。失败时（典型为 Windows 上 rename
// 不能覆盖已存在文件）不删除旧目标，而是把旧目标 rename 成同级备份，再
// rename 新文件；任一步失败都尽力回滚，旧档不会在替换完成前消失。
func commitFile(tmpName, dst string) error {
	return commitFileWith(tmpName, dst, commitFileOps{rename: os.Rename, remove: os.Remove})
}

// commitFileOps 抽象提交与备份清理使用的文件系统操作，便于测试 Windows
// 专属备份路径上“新档已提交但备份删除失败”的分支。
type commitFileOps struct {
	rename func(oldpath, newpath string) error
	remove func(path string) error
}

func commitFileWith(tmpName, dst string, ops commitFileOps) error {
	renameErr := ops.rename(tmpName, dst)
	if renameErr == nil {
		return nil
	}
	dstInfo, statErr := os.Lstat(dst)
	if statErr != nil {
		return fmt.Errorf("archive: commit %q: %w", dst, renameErr)
	}
	if !dstInfo.Mode().IsRegular() {
		// rename 失败且目标是目录等非普通文件：不能把它当旧档 rename 成
		// 备份，否则整个目录会从原位消失。留给调用方处理。
		return errors.Join(
			fmt.Errorf("archive: commit %q: %w", dst, renameErr),
			fmt.Errorf("%w: destination %q is not a regular file", ErrUnsafeDestination, dst),
		)
	}

	parent := filepath.Dir(dst)
	backupFile, err := os.CreateTemp(parent, ".archive-old-*")
	if err != nil {
		return fmt.Errorf("archive: prepare backup for %q: %w", dst, err)
	}
	backupName := backupFile.Name()
	if err := backupFile.Close(); err != nil {
		_ = os.Remove(backupName)
		return fmt.Errorf("archive: prepare backup for %q: %w", dst, err)
	}
	// CreateTemp 已创建空文件，rename 需要目标不存在。
	if err := os.Remove(backupName); err != nil {
		return fmt.Errorf("archive: prepare backup for %q: %w", dst, err)
	}
	if err := ops.rename(dst, backupName); err != nil {
		return fmt.Errorf("archive: back up %q: %w", dst, err)
	}
	if err := ops.rename(tmpName, dst); err != nil {
		// 回滚：把旧档放回原位。回滚失败时报告两个错误，旧档仍在 backupName。
		if rollbackErr := ops.rename(backupName, dst); rollbackErr != nil {
			return errors.Join(
				fmt.Errorf("archive: commit %q: %w", dst, err),
				fmt.Errorf("archive: restore %q from %q: %w", dst, backupName, rollbackErr),
			)
		}
		return fmt.Errorf("archive: commit %q: %w", dst, err)
	}
	if err := ops.remove(backupName); err != nil {
		// 新档已经就位，归档本身可用；用专用哨兵让调用方区分“提交失败”
		// 与“提交成功但旧档备份残留”。
		return fmt.Errorf("%w: %w", ErrBackupLeftover, fmt.Errorf("archive: %q committed, but backup %q could not be removed: %w", dst, backupName, err))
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

// commitFSOps 抽象提交阶段用到的文件系统操作，便于测试回滚、清理失败等
// 极端分支；生产路径始终使用 defaultCommitFSOps。
type commitFSOps struct {
	rename    func(oldpath, newpath string) error
	removeAll func(path string) error
}

var defaultCommitFSOps = commitFSOps{rename: os.Rename, removeAll: os.RemoveAll}

// destinationCommitLocks 按目标路径序列化同一进程内的目录提交。并发解压到
// 同一目标时，如果没有这把锁，两个提交会互相把对方刚 rename 到位的目录
// 当成“旧目标”移走备份，失败回滚时还会 RemoveAll 掉胜者的整棵树。
var destinationCommitLocks sync.Map // map[string]*sync.Mutex

// destinationCommitLock 返回 absDst 对应的进程内互斥锁。key 解析父目录的
// 符号链接，使指向同一目标的不同写法得到同一把锁；父目录尚不可解析时退回
// filepath.Clean。
func destinationCommitLock(absDst string) *sync.Mutex {
	key := destinationCommitKey(absDst)
	if mu, ok := destinationCommitLocks.Load(key); ok {
		return mu.(*sync.Mutex)
	}
	mu, _ := destinationCommitLocks.LoadOrStore(key, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

func destinationCommitKey(absDst string) string {
	parent := filepath.Dir(absDst)
	base := filepath.Base(absDst)
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(resolved, base)
	}
	return filepath.Clean(absDst)
}

// commitDir 把临时目录落到最终位置。目标不存在时直接 rename；目标已存在
// 时先把旧目录改名备份，再把解压结果 rename 到位，最后把旧目录中未被
// 归档覆盖的条目合并回来。正常失败路径会回滚到原始目标目录；若回滚本身
// 失败，旧内容保留在备份目录中（目标可能已部分合并），错误中会给出路径。
//
// 提交与回滚都带目标身份校验：若目标在 rename 之后被另一个进程的解压替换，
// 回滚不会删除或覆盖那份结果，而是保留备份（及其 StagingBackup 标记）并
// 返回 ErrDestinationConflict。进程内的并发解压由 destinationCommitLocks
// 串行化（见 decompress）。
func commitDir(tempRoot, dst string) error {
	return commitDirWith(tempRoot, dst, defaultCommitFSOps)
}

func commitDirWith(tempRoot, dst string, ops commitFSOps) (err error) {
	dstInfo, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		if err := ops.rename(tempRoot, dst); err != nil {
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

	// 记录待提交树的身份：rename 之后 dst 应与它相同。若 rename 期间目标
	// 就被并发解压替换，rename 之后与 mergeMissing 之前的 Lstat 会发现
	// 不一致，从而避免把别人的结果当成回滚对象。
	tempRootInfo, tempRootStatErr := os.Lstat(tempRoot)
	if tempRootStatErr != nil {
		tempRootInfo = nil
	}

	parent := filepath.Dir(dst)
	backup, err := os.MkdirTemp(parent, ".archive-backup-*")
	if err != nil {
		return fmt.Errorf("archive: create backup directory: %w", err)
	}
	if err := os.Remove(backup); err != nil {
		return fmt.Errorf("archive: prepare backup directory: %w", err)
	}
	// 先写标记再移走目标：若在两者之间崩溃，旧目标会变成没有标记的孤儿备份
	// 目录，清理流程既不会识别也不会删除它。反过来预先多写一个标记是无害的
	// （清理流程按标记删除整个备份目录），rename 失败时再撤掉。
	if err := writeStagingMarker(backup, StagingBackup); err != nil {
		return err
	}
	if err := ops.rename(dst, backup); err != nil {
		_ = removeStagingMarker(backup)
		return fmt.Errorf("archive: backup destination %q: %w", dst, err)
	}
	restored := false
	rollbackBlocked := false
	// committed 是本次提交成功 rename 到 dst 的目录身份；nil 表示无法确定
	// 身份（rename 未成功或 Lstat 失败），此时保持原有的回滚行为。
	var committed os.FileInfo
	conflictErr := func() error {
		return fmt.Errorf("%w: destination %q was replaced by a concurrent extraction; backup of the previous destination preserved at %q", ErrDestinationConflict, dst, backup)
	}
	defer func() {
		if restored || rollbackBlocked {
			return
		}
		// 回滚前再次确认 dst 仍是本次提交的那棵树。若已被并发解压替换，
		// 删除它会造成数据丢失：保留备份（含标记）并报告冲突。
		if committed != nil {
			if current, statErr := os.Lstat(dst); statErr == nil && !os.SameFile(committed, current) {
				rollbackBlocked = true
				err = errors.Join(err, conflictErr())
				return
			}
		}
		// 回滚：删除新目录，去掉暂存标记，恢复备份。回滚本身失败时与原
		// 错误合并返回，避免目标目录处于未知状态却只报告最初的错误。
		var rollbackErr error
		if rmErr := ops.removeAll(dst); rmErr != nil {
			rollbackErr = fmt.Errorf("remove new destination: %w", rmErr)
		}
		markerErr := removeStagingMarker(backup)
		if markerErr != nil {
			// 标记没去掉就不要再 rename，否则标记会被带进恢复后的目标目录。
			rollbackErr = errors.Join(rollbackErr, markerErr)
		} else if renameErr := ops.rename(backup, dst); renameErr != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore backup: %w", renameErr))
		}
		if rollbackErr != nil {
			err = errors.Join(err, fmt.Errorf("archive: rollback destination %q: %w", dst, rollbackErr))
		}
	}()

	if renameErr := ops.rename(tempRoot, dst); renameErr != nil {
		return fmt.Errorf("archive: commit extraction: %w", renameErr)
	}
	// 记录 dst 现在的身份。若与 rename 前 tempRoot 的身份不一致，说明目标
	// 在 rename 调用内就被并发解压替换；此时不合并、不回滚，保留备份。
	if info, statErr := os.Lstat(dst); statErr == nil && info != nil {
		if tempRootInfo != nil && !os.SameFile(tempRootInfo, info) {
			rollbackBlocked = true
			return errors.Join(err, conflictErr())
		}
		committed = info
	}
	// 提交窗口内并发的 CleanupStaging 可能把预留的标记当作孤儿删掉，这里补写
	// 一次，保证备份目录在合并/清理期间始终可被识别。已存在时忽略。
	if err := writeStagingMarker(backup, StagingBackup); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	// 合并前复核目标身份：rename 与合并之间同样可能被并发解压替换。
	if committed != nil {
		if current, statErr := os.Lstat(dst); statErr == nil && !os.SameFile(committed, current) {
			rollbackBlocked = true
			return errors.Join(err, conflictErr())
		}
	}
	moves := make([]mergeMove, 0, 8)
	if err := mergeMissing(backup, dst, &moves, ops.rename); err != nil {
		// 先撤销已移动的旧条目；若撤销本身失败，不能继续删除新目标，
		// 否则未还原的条目会永久丢失。此时保留备份目录供人工恢复。
		var undoErr error
		for i := len(moves) - 1; i >= 0; i-- {
			if moveErr := ops.rename(moves[i].to, moves[i].from); moveErr != nil {
				undoErr = errors.Join(undoErr, fmt.Errorf("undo merge of %q: %w", moves[i].to, moveErr))
			}
		}
		if undoErr != nil {
			rollbackBlocked = true
			return errors.Join(err, fmt.Errorf("archive: merge rollback failed, old destination preserved at %q: %w", backup, undoErr))
		}
		return err
	}
	restored = true
	// 目标内容已提交，备份清理是尽力而为：清理失败不应把成功的解压报告
	// 为失败，最多遗留一个 .archive-backup-* 目录。测试可通过 ops 注入
	// removeAll 失败来覆盖该分支。
	if rmErr := ops.removeAll(backup); rmErr == nil {
		_ = removeStagingMarker(backup)
	}
	return nil
}

// quotaReader 在压缩时按实际读取的源字节数复核单文件与总量上限。遍历阶段
// 的预检基于 stat 大小；源文件在扫描后继续增长时可能绕过预检，这里以真实
// 读取量为准兜底（zip 统计未压缩字节，tar 同理，与声明大小口径一致）。
type quotaReader struct {
	r        io.Reader
	read     int64
	total    *int64
	maxFile  int64
	maxTotal int64
}

func (q *quotaReader) Read(p []byte) (int, error) {
	n, err := q.r.Read(p)
	q.read += int64(n)
	*q.total += int64(n)
	if q.maxFile > 0 && q.read > q.maxFile {
		return n, ErrFileSizeExceeded
	}
	if q.maxTotal > 0 && *q.total > q.maxTotal {
		return n, ErrTotalSizeExceeded
	}
	return n, err
}

// mergeMove 记录合并过程中移动过的条目，用于失败时按相反顺序回滚。
type mergeMove struct {
	from string
	to   string
}

// mergeMissing 把旧目标目录 backupRoot 中未被新解压结果覆盖的条目合并到
// dstRoot。dstRoot 中已存在的路径优先（归档内容获胜）；只有“旧目录对
// 新文件”的类型冲突会返回 ErrDestinationConflict，与历史行为保持一致。
func mergeMissing(backupRoot, dstRoot string, moves *[]mergeMove, rename func(oldpath, newpath string) error) error {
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
			if err := rename(srcPath, dstPath); err != nil {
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
				if err := mergeMissing(srcPath, dstPath, moves, rename); err != nil {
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
