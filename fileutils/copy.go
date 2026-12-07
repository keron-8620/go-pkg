//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// CopyFile 从源路径复制单个文件到目标路径。
//
// 目标是已存在目录时自动拼接源文件名；否则按目标路径写入。写入通过同目录
// 临时文件 + rename 完成，覆盖已存在文件时是原子的，并且会用源文件权限
// 替换目标符号链接，而不是跟随链接写到链接目标。源路径是符号链接时跟随
// 链接读取内容。mtime 保留，atime 使用当前时间。
//
// 默认会对文件内容和父目录执行 fsync；需要更高吞吐且能接受崩溃时丢失最近
// 写入时，使用 CopyFileWithOptions + CopyOptions{NoSync: true}。
//
// 示例:
//
//	CopyFile(context.Background(), "/tmp/src.txt", "/tmp/dst.txt") // 直接复制
//	CopyFile(context.Background(), "/tmp/src.txt", "/tmp/dir/")    // 复制到目录
func CopyFile(ctx context.Context, src, dst string) error {
	return copyFile(ctx, src, dst, true)
}

// CopyFileWithOptions 与 CopyFile 相同，但允许控制持久化行为。
func CopyFileWithOptions(ctx context.Context, src, dst string, opts CopyOptions) error {
	return copyFileOpts(ctx, src, dst, true, opts)
}

// copyFile 是 CopyFile 的内部实现；overwrite=false 时通过 O_EXCL/硬链接
// 保证不会覆盖并发创建的目标文件。
func copyFile(ctx context.Context, src, dst string, overwrite bool) error {
	return copyFileOpts(ctx, src, dst, overwrite, CopyOptions{})
}

func copyFileOpts(ctx context.Context, src, dst string, overwrite bool, opts CopyOptions) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(src); err != nil {
		return fmt.Errorf("validate source path: %w", err)
	}
	if err := ValidatePath(dst); err != nil {
		return fmt.Errorf("validate destination path: %w", err)
	}

	// 先用 Stat 分类（不会阻塞 FIFO），打开后再用 fstat 确认仍是同一个
	// inode（TOCTOU）：若 Stat 与 Open 之间源被替换，直接报错，避免复制到
	// 校验之外的内容。
	srcInfo, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source file, src=%s: %w", src, err)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("source path is a directory, cannot copy as file, src=%s: %w", src, ErrIsDirectory)
	}
	if !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("source path is not a regular file, cannot copy, src=%s, mode=%s: %w", src, srcInfo.Mode(), ErrNotRegular)
	}

	dst = cleanPath(dst)
	dstInfo, err := os.Lstat(dst)
	if err == nil {
		if dstInfo.IsDir() {
			dst = filepath.Join(dst, filepath.Base(src))
			if joinedInfo, joinErr := os.Lstat(dst); joinErr == nil {
				if joinedInfo.IsDir() {
					return newJoinedError(fmt.Sprintf("destination path is a directory, cannot write file, dst=%s", dst), ErrTypeConflict, ErrPathExist)
				}
				if os.SameFile(srcInfo, joinedInfo) {
					return nil
				}
				if !overwrite {
					return errFileExists(dst)
				}
			} else if !errors.Is(joinErr, os.ErrNotExist) {
				return fmt.Errorf("inspect destination path, dst=%s: %w", dst, joinErr)
			}
		} else if os.SameFile(srcInfo, dstInfo) {
			return nil
		} else if !overwrite {
			return errFileExists(dst)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect destination path, dst=%s: %w", dst, err)
	}

	// 通过符号链接指向自身时（例如 src 与 dst 是同一路径的链接写法），
	// os.SameFile 无法识别链接 inode 与目标 inode，需解析后比较；否则会把
	// 链接本身替换成普通文件。
	if sameResolvedPath(src, dst) {
		return nil
	}

	if err := EnsureParentDir(dst); err != nil {
		return fmt.Errorf("ensure parent directory: %w", err)
	}

	// 与 serializer 的原子写入（serializer/utils.go writeFileAtomic）共享
	// “临时文件（0600）-> 写入 -> Chmod -> Sync -> Rename”骨架，但语义有意
	// 不同：CopyFile 替换符号链接本身（不跟随目标），serializer.WriteFile 跟随
	// 符号链接写穿；CopyFile 只保留 os.ModePerm。两者是独立模块，无法共享
	// 实现；改动其中一处时请同步检查另一处。
	// Chmod 放在写入之后：CreateTemp 默认 0600，复制期间即使进程崩溃，
	// 临时文件也不会带着源文件的宽权限暴露半写内容。
	tempFile, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary destination file, dst=%s: %w", dst, err)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()

	// 目标判定完成后再打开源：源与目标相同（no-op）时不必要求读权限。
	// 打开后用 fstat 确认仍是 Stat 看到的同一个 inode（TOCTOU）；若源在
	// 检查与打开之间被替换，直接报错，不复制校验之外的内容。
	srcFile, err := os.Open(src) // #nosec G304 -- caller-provided source path
	if err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("open source file, src=%s: %w", src, err)
	}
	defer func() { _ = srcFile.Close() }()

	openedInfo, err := srcFile.Stat()
	if err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("stat source file, src=%s: %w", src, err)
	}
	if !os.SameFile(srcInfo, openedInfo) || !openedInfo.Mode().IsRegular() {
		_ = tempFile.Close()
		return fmt.Errorf("source file changed during inspection, src=%s: %w", src, ErrNotRegular)
	}

	if err := copyFileData(ctx, tempFile, srcFile, opts); err != nil {
		_ = tempFile.Close()
		return err
	}
	if err := tempFile.Chmod(srcInfo.Mode().Perm()); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("set temporary file permissions, temp=%s: %w", tempPath, err)
	}
	if opts.PreserveXattrs {
		if err := copyFileXattrs(src, tempPath); err != nil {
			_ = tempFile.Close()
			return err
		}
	}
	// 先恢复 mtime 再 fsync：否则崩溃时可能数据已落盘而 mtime 仍是
	// 1970/零值。Chtimes 通过路径作用于打开中的临时文件，与关闭后执行等价。
	if err := os.Chtimes(tempPath, time.Now(), srcInfo.ModTime()); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("set file times, temp=%s: %w", tempPath, err)
	}
	if !opts.NoSync {
		if err := tempFile.Sync(); err != nil {
			_ = tempFile.Close()
			return fmt.Errorf("fsync destination file: %w", err)
		}
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("close temporary destination file: %w", err)
	}
	// 两条路径统一为“落盘 → 应用元数据 → 同步父目录”。no-overwrite 路径
	// 先创建目标，元数据只能在其后应用，因此把父目录同步从辅助函数中
	// 拆出，避免元数据落在一个已经同步过的目录项上。
	if !overwrite {
		if err := createExclusiveFromTempOptsNoSyncDir(ctx, tempPath, dst, opts); err != nil {
			return err
		}
	} else if err := replaceFile(tempPath, dst); err != nil {
		return err
	}
	if err := applyFileMetadata(dst, srcInfo, opts); err != nil {
		return err
	}
	if opts.NoSync {
		return nil
	}
	return syncDir(filepath.Dir(dst))
}

// copySymlink 复制符号链接本身（不跟随链接目标）。
// 目标已存在且链接目标一致时跳过；目标为目录时拒绝覆盖，避免误删目录树。
func copySymlink(ctx context.Context, src, dst string, opts CopyOptions) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(src); err != nil {
		return fmt.Errorf("validate source path: %w", err)
	}
	if err := ValidatePath(dst); err != nil {
		return fmt.Errorf("validate destination path: %w", err)
	}

	linkTarget, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("read symlink, src=%s: %w", src, err)
	}

	dstInfo, lErr := os.Lstat(dst)
	switch {
	case lErr == nil:
		if dstInfo.Mode()&os.ModeSymlink != 0 {
			if existing, rErr := os.Readlink(dst); rErr == nil && existing == linkTarget {
				return nil
			}
		}
		if dstInfo.IsDir() {
			return fmt.Errorf("destination path is a directory, refusing to replace with symlink, dst=%s: %w", dst, ErrIsDirectory)
		}
		if err := replaceSymlink(linkTarget, dst); err != nil {
			return err
		}
		srcInfo, err := os.Lstat(src)
		if err != nil {
			return fmt.Errorf("stat source symlink, src=%s: %w", src, err)
		}
		return applySymlinkMetadata(dst, srcInfo, opts)
	case !errors.Is(lErr, os.ErrNotExist):
		return fmt.Errorf("inspect destination path, dst=%s: %w", dst, lErr)
	}

	if err := os.Symlink(linkTarget, dst); err != nil {
		return fmt.Errorf(
			"create symlink, src=%s, dst=%s, link_target=%s: %w",
			src,
			dst,
			linkTarget,
			err,
		)
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source symlink, src=%s: %w", src, err)
	}
	return applySymlinkMetadata(dst, srcInfo, opts)
}

// replaceSymlink 原子地把 dst 替换为指向 target 的符号链接：先在 dst 所在
// 目录创建临时链接，再通过 rename 一步替换。相比“先 Remove 再 Symlink”，
// 进程在两步之间中断时不会让 dst 消失。
func replaceSymlink(target, dst string) error {
	parent := filepath.Dir(dst)
	tempDir, err := os.MkdirTemp(parent, "."+filepath.Base(dst)+".link-*")
	if err != nil {
		return fmt.Errorf("create temporary symlink directory, dst=%s: %w", dst, err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()
	tempLink := filepath.Join(tempDir, "link")
	if err := os.Symlink(target, tempLink); err != nil {
		return fmt.Errorf("create temporary symlink, dst=%s: %w", dst, err)
	}
	if err := os.Rename(tempLink, dst); err != nil {
		return fmt.Errorf("replace destination path with symlink, dst=%s: %w", dst, err)
	}
	return nil
}

// linkFile 在 dstPath 处创建指向 existing 的硬链接：先在同目录建临时硬链接，
// 再 rename 到目标，保证覆盖已有文件时也是原子的。
func linkFile(ctx context.Context, existing, dstPath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), "."+filepath.Base(dstPath)+".link-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Remove(tmpName)
	if err := os.Link(existing, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// copySymlinkExclusive 创建符号链接，目标已存在时返回 errFileExists 而不会
// 删除或覆盖目标。SyncNewFiles 使用它消除“先 Lstat 再删除”的竞态：即使
// 目标在检查与创建之间被并发创建，也只会得到 os.ErrExist 并跳过。
func copySymlinkExclusive(ctx context.Context, src, dst string, opts CopyOptions) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(src); err != nil {
		return fmt.Errorf("validate source path: %w", err)
	}
	if err := ValidatePath(dst); err != nil {
		return fmt.Errorf("validate destination path: %w", err)
	}
	linkTarget, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("read symlink, src=%s: %w", src, err)
	}
	if err := os.Symlink(linkTarget, dst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errFileExists(dst)
		}
		return fmt.Errorf(
			"create symlink, src=%s, dst=%s, link_target=%s: %w",
			src,
			dst,
			linkTarget,
			err,
		)
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source symlink, src=%s: %w", src, err)
	}
	return applySymlinkMetadata(dst, srcInfo, opts)
}

// CopyDir 复制目录树从源到目标。
//
// copyContents 为 true 时，把 src 内的所有内容复制到 dst（类似 cp -r src/. dst）。
// copyContents 为 false 时采用 cp -r src dst 语义：dst 不存在则复制为 dst；
// dst 是已存在目录则复制为 dst/<src 的目录名>。
//
// 源目录本身不能是符号链接；目录树内部的符号链接按链接本身复制，不跟随链接目标。
// src 与 dst 解析符号链接后指向同一路径时直接返回 nil（no-op），不会创建嵌套
// 目录；dst 本身是指向 src 的符号链接也属于该情况，需要按独立目录处理时请
// 先对 dst 调用 filepath.EvalSymlinks。
// 目标位于源内部时返回 ErrDestinationInsideSource，避免无限递归。若本次调用
// 新建了目标目录，复制失败会尽力删除该目录；若目标已存在，已复制的条目会保留。
//
// 默认复制文件内容、权限位与 mtime；属主/属组、xattr、setuid/setgid/sticky
// 位、硬链接关系与稀疏布局默认不保留，可通过 CopyOptions 的 PreserveOwner、
// PreserveXattrs、PreserveModeBits、PreserveHardlinks 与 Sparse 按需开启。
// 目录层级上限为 100 层（含根目录）。默认对每个文件及其父目录执行 fsync；
// 批量复制时可用 CopyDirWithOptions + CopyOptions{NoSync: true} 跳过 fsync
// 以提升吞吐。
//
// 示例:
//
//	CopyDir(context.Background(), "/tmp/src", "/tmp/dst", false) // dst 不存在: /tmp/dst/[src 的内容]
//	CopyDir(context.Background(), "/tmp/src", "/tmp/dst", true)  // /tmp/dst/[src 的内容]
func CopyDir(ctx context.Context, src, dst string, copyContents bool) error {
	return copyDir(ctx, src, dst, copyContents, 0)
}

// CopyDirWithOptions 与 CopyDir 相同，但允许控制持久化行为。
func CopyDirWithOptions(ctx context.Context, src, dst string, copyContents bool, opts CopyOptions) error {
	return copyDirOpts(ctx, src, dst, copyContents, 0, opts, nil)
}

func copyDir(ctx context.Context, src, dst string, copyContents bool, depth int) (retErr error) {
	return copyDirOpts(ctx, src, dst, copyContents, depth, CopyOptions{}, nil)
}

func copyDirOpts(
	ctx context.Context,
	src, dst string,
	copyContents bool,
	depth int,
	opts CopyOptions,
	links map[fileKey]string,
) (retErr error) {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if depth >= maxTreeDepth {
		return fmt.Errorf("copy directory depth limit exceeded %d, src=%s", maxTreeDepth, src)
	}
	if opts.PreserveHardlinks && links == nil {
		links = make(map[fileKey]string)
	}
	if err := ValidatePath(src); err != nil {
		return fmt.Errorf("validate source path: %w", err)
	}
	if err := ValidatePath(dst); err != nil {
		return fmt.Errorf("validate destination path: %w", err)
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat source directory, src=%s: %w", src, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source directory must not be a symlink, src=%s: %w", src, ErrSymlink)
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("source path is not a directory, cannot copy as directory, src=%s: %w", src, ErrIsDirectory)
	}

	// 同一路径（含通过符号链接指向同一目录的写法）直接 no-op，避免
	// copyContents=true 被误报“目标位于源内部”，或 false 时创建 src/src 嵌套。
	//
	// os.SameFile 依据设备号/inode 判断，能正确处理大小写不敏感文件系统上
	// /A 与 /a 这类路径别名；后续的 sameResolvedPath 只做大小写敏感比较，
	// 避免在大小写敏感文件系统上把两个不同目录误判为同一目录。
	if dstInfo, statErr := os.Stat(dst); statErr == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}
	if sameResolvedPath(src, dst) {
		return nil
	}

	dst = cleanPath(dst)
	dest := dst
	if !copyContents {
		dstInfo, statErr := os.Lstat(dst)
		switch {
		case statErr == nil:
			if dstInfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("destination path must not be a symlink, dst=%s: %w", dst, ErrSymlink)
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

	if err := ensureNotWithinSource(src, dest); err != nil {
		return err
	}

	destInfo, statErr := os.Lstat(dest)
	switch {
	case statErr == nil:
		if destInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination path must not be a symlink, dest=%s: %w", dest, ErrSymlink)
		}
		if !destInfo.IsDir() {
			return fmt.Errorf("destination path exists and is not a directory, dest=%s: %w", dest, ErrPathExist)
		}
	case !errors.Is(statErr, os.ErrNotExist):
		return fmt.Errorf("inspect destination directory, dest=%s: %w", dest, statErr)
	}
	// 创建时先保留属主写/执行权限，复制子项后再恢复源目录权限，
	// 否则只读源目录（如 0555）会因目标不可写而复制失败。目录已存在时
	// mkdirExclusive 不会应用该权限，因此无条件附加 0700 不影响已有目录。
	mkdirPerm := srcInfo.Mode().Perm() | 0o700
	created, mkdirErr := mkdirExclusive(dest, mkdirPerm)
	if mkdirErr != nil {
		return fmt.Errorf("create destination directory, dest=%s: %w", dest, mkdirErr)
	}
	if created {
		// 仅清理本次调用真正新建的目标目录；已存在目录（包括在检查与创建
		// 之间被其他进程创建的目录）中的条目可能属于用户，不能整体删除。
		// 根目录保护避免极端目标路径误删。
		defer func() {
			if retErr != nil && filepath.Dir(dest) != dest {
				_ = os.RemoveAll(dest)
			}
		}()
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

		// 目标已存在同名条目且类型不匹配时明确报错。尤其不能把“源文件、
		// 目标同名目录”交给 copyFile 自动拼成 dst/name/name，那会静默产生
		// 错误层级而不是报冲突。
		targetInfo, targetErr := os.Lstat(dstPath)
		if targetErr == nil {
			if entryInfo.IsDir() && !targetInfo.IsDir() {
				return newJoinedError(fmt.Sprintf("destination has a non-directory with the same name, cannot overwrite with a directory, src_path=%s, dst_path=%s", srcPath, dstPath), ErrTypeConflict, ErrPathExist)
			}
			if !entryInfo.IsDir() && targetInfo.IsDir() {
				return newJoinedError(fmt.Sprintf("destination has a directory with the same name, cannot overwrite with a file or link, src_path=%s, dst_path=%s", srcPath, dstPath), ErrTypeConflict, ErrPathExist)
			}
		} else if !errors.Is(targetErr, os.ErrNotExist) {
			return fmt.Errorf("inspect destination entry, dst_path=%s: %w", dstPath, targetErr)
		}

		switch {
		case entryInfo.Mode()&os.ModeSymlink != 0:
			if err := copySymlink(ctx, srcPath, dstPath, opts); err != nil {
				return fmt.Errorf("copy symlink %q: %w", entry.Name(), err)
			}
		case entryInfo.IsDir():
			if err := copyDirOpts(ctx, srcPath, dstPath, true, depth+1, opts, links); err != nil {
				return fmt.Errorf("copy subdirectory %q: %w", entry.Name(), err)
			}
		case entryInfo.Mode().IsRegular():
			if opts.PreserveHardlinks && linkCount(entryInfo) > 1 {
				if key, ok := fileKeyOf(entryInfo); ok {
					if first, seen := links[key]; seen {
						if err := linkFile(ctx, first, dstPath); err == nil {
							continue
						}
						// 硬链接创建失败（跨设备、达到上限等）时回退为复制。
					} else {
						if err := copyFileOpts(ctx, srcPath, dstPath, true, opts); err != nil {
							return fmt.Errorf("copy file %q: %w", entry.Name(), err)
						}
						links[key] = dstPath
						continue
					}
				}
			}
			if err := copyFileOpts(ctx, srcPath, dstPath, true, opts); err != nil {
				return fmt.Errorf("copy file %q: %w", entry.Name(), err)
			}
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
