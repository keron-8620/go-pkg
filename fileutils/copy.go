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

// CopyFile 从源路径复制单个文件到目标路径。
//
// 目标是已存在目录时自动拼接源文件名；否则按目标路径写入。写入通过同目录
// 临时文件 + rename 完成，覆盖已存在文件时是原子的，并且会用源文件权限
// 替换目标符号链接，而不是跟随链接写到链接目标。mtime 保留，atime 使用当前时间。
//
// 示例:
//
//	CopyFile(context.Background(), "/tmp/src.txt", "/tmp/dst.txt") // 直接复制
//	CopyFile(context.Background(), "/tmp/src.txt", "/tmp/dir/")    // 复制到目录
func CopyFile(ctx context.Context, src, dst string) error {
	return copyFile(ctx, src, dst, true)
}

// copyFile 是 CopyFile 的内部实现；overwrite=false 时通过 O_EXCL/硬链接
// 保证不会覆盖并发创建的目标文件。
func copyFile(ctx context.Context, src, dst string, overwrite bool) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, src); err != nil {
		return fmt.Errorf("源路径校验失败: %w", err)
	}
	if err := ValidatePath(ctx, dst); err != nil {
		return fmt.Errorf("目标路径校验失败: %w", err)
	}

	srcInfo, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("获取源文件信息失败, src=%s: %w", src, err)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("源路径是目录，无法复制为文件, src=%s", src)
	}
	if !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("源路径不是普通文件，无法复制, src=%s, mode=%s", src, srcInfo.Mode())
	}

	dst = cleanPath(dst)
	dstInfo, err := os.Lstat(dst)
	if err == nil {
		if dstInfo.IsDir() {
			dst = filepath.Join(dst, filepath.Base(src))
			if joinedInfo, joinErr := os.Lstat(dst); joinErr == nil {
				if joinedInfo.IsDir() {
					return fmt.Errorf("目标路径是目录，无法写入文件, dst=%s", dst)
				}
				if os.SameFile(srcInfo, joinedInfo) {
					return nil
				}
				if !overwrite {
					return errFileExists(dst)
				}
			} else if !errors.Is(joinErr, os.ErrNotExist) {
				return fmt.Errorf("检查目标路径失败, dst=%s: %w", dst, joinErr)
			}
		} else if os.SameFile(srcInfo, dstInfo) {
			return nil
		} else if !overwrite {
			return errFileExists(dst)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查目标路径失败, dst=%s: %w", dst, err)
	}

	// 通过符号链接指向自身时（例如 src 与 dst 是同一路径的链接写法），
	// os.SameFile 无法识别链接 inode 与目标 inode，需解析后比较；否则会把
	// 链接本身替换成普通文件。
	if sameResolvedPath(src, dst) {
		return nil
	}

	if err := EnsureParentDir(ctx, dst); err != nil {
		return fmt.Errorf("确保父目录存在失败: %w", err)
	}

	srcFile, err := os.Open(src) // #nosec G304 -- caller-provided source path
	if err != nil {
		return fmt.Errorf("打开源文件失败, src=%s: %w", src, err)
	}
	defer func() { _ = srcFile.Close() }()

	tempFile, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return fmt.Errorf("创建目标临时文件失败, dst=%s: %w", dst, err)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()

	if err := tempFile.Chmod(srcInfo.Mode().Perm()); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("设置临时文件权限失败, temp=%s: %w", tempPath, err)
	}

	buffer := make([]byte, 64*1024)
	if _, err := io.CopyBuffer(tempFile, ctxReader{ctx: ctx, r: srcFile}, buffer); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("复制文件内容失败: %w", err)
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("同步目标文件到磁盘失败: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("关闭目标临时文件失败: %w", err)
	}
	if err := os.Chtimes(tempPath, time.Now(), srcInfo.ModTime()); err != nil {
		return fmt.Errorf("设置文件时间失败, temp=%s: %w", tempPath, err)
	}
	if !overwrite {
		return createExclusiveFromTemp(ctx, tempPath, dst)
	}
	if err := replaceFile(tempPath, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

// copySymlink 复制符号链接本身（不跟随链接目标）。
// 目标已存在且链接目标一致时跳过；目标为目录时拒绝覆盖，避免误删目录树。
func copySymlink(ctx context.Context, src, dst string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, src); err != nil {
		return fmt.Errorf("源路径校验失败: %w", err)
	}
	if err := ValidatePath(ctx, dst); err != nil {
		return fmt.Errorf("目标路径校验失败: %w", err)
	}

	linkTarget, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("读取符号链接失败, src=%s: %w", src, err)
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
			return fmt.Errorf("目标路径是目录，拒绝用符号链接覆盖, dst=%s", dst)
		}
		if err := os.Remove(dst); err != nil {
			return fmt.Errorf("清理已存在的目标路径失败, dst=%s: %w", dst, err)
		}
	case !errors.Is(lErr, os.ErrNotExist):
		return fmt.Errorf("检查目标路径失败, dst=%s: %w", dst, lErr)
	}

	if err := os.Symlink(linkTarget, dst); err != nil {
		return fmt.Errorf(
			"创建符号链接失败, src=%s, dst=%s, link_target=%s: %w",
			src,
			dst,
			linkTarget,
			err,
		)
	}
	return nil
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
// 复制只保证文件内容、权限位与 mtime 一致；属主/属组、ACL、xattr、
// setuid/setgid/sticky 位、硬链接关系与稀疏文件不会被保留。
//
// 示例:
//
//	CopyDir(context.Background(), "/tmp/src", "/tmp/dst", false) // dst 不存在: /tmp/dst/[src 的内容]
//	CopyDir(context.Background(), "/tmp/src", "/tmp/dst", true)  // /tmp/dst/[src 的内容]
func CopyDir(ctx context.Context, src, dst string, copyContents bool) error {
	return copyDir(ctx, src, dst, copyContents, 0)
}

const maxCopyDepth = 100

func copyDir(ctx context.Context, src, dst string, copyContents bool, depth int) (retErr error) {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if depth > maxCopyDepth {
		return fmt.Errorf("复制目录层级超过上限 %d, src=%s", maxCopyDepth, src)
	}
	if err := ValidatePath(ctx, src); err != nil {
		return fmt.Errorf("源路径校验失败: %w", err)
	}
	if err := ValidatePath(ctx, dst); err != nil {
		return fmt.Errorf("目标路径校验失败: %w", err)
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("获取源目录信息失败, src=%s: %w", src, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("源目录不能是符号链接, src=%s", src)
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("源路径不是目录，无法复制为目录, src=%s", src)
	}

	// 同一路径（含通过符号链接指向同一目录的写法）直接 no-op，避免
	// copyContents=true 被误报“目标位于源内部”，或 false 时创建 src/src 嵌套。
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
				return fmt.Errorf("目标路径不能是符号链接, dst=%s", dst)
			}
			if os.SameFile(srcInfo, dstInfo) {
				return nil
			}
			if dstInfo.IsDir() {
				dest = filepath.Join(dst, filepath.Base(src))
			}
		case !errors.Is(statErr, os.ErrNotExist):
			return fmt.Errorf("检查目标路径失败, dst=%s: %w", dst, statErr)
		}
	}

	if err := ensureNotWithinSource(src, dest); err != nil {
		return err
	}

	created := false
	destInfo, statErr := os.Lstat(dest)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		created = true
	case statErr != nil:
		return fmt.Errorf("检查目标目录失败, dest=%s: %w", dest, statErr)
	case destInfo.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("目标路径不能是符号链接, dest=%s", dest)
	}
	if created {
		// 仅清理本次调用新建的目标目录；已存在目录中的条目可能属于用户，
		// 不能整体删除。根目录保护避免极端目标路径误删。
		defer func() {
			if retErr != nil && filepath.Dir(dest) != dest {
				_ = os.RemoveAll(dest)
			}
		}()
	}
	mkdirPerm := srcInfo.Mode().Perm()
	if created {
		// 先保留属主写/执行权限，复制子项后再恢复源目录权限，
		// 否则只读源目录（如 0555）会因目标不可写而复制失败。
		mkdirPerm |= 0o700
	}
	if err := MkdirAll(ctx, dest, mkdirPerm); err != nil {
		return fmt.Errorf("创建目标目录失败, dest=%s: %w", dest, err)
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("读取源目录条目失败, src=%s: %w", src, err)
	}

	for _, entry := range entries {
		if err := checkContext(ctx); err != nil {
			return err
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dest, entry.Name())

		entryInfo, err := entry.Info()
		if err != nil {
			return fmt.Errorf("获取条目信息失败, entry_name=%s: %w", entry.Name(), err)
		}

		// 目标已存在同名条目且类型不匹配时明确报错。尤其不能把“源文件、
		// 目标同名目录”交给 copyFile 自动拼成 dst/name/name，那会静默产生
		// 错误层级而不是报冲突。
		targetInfo, targetErr := os.Lstat(dstPath)
		if targetErr == nil {
			if entryInfo.IsDir() && !targetInfo.IsDir() {
				return fmt.Errorf("目标已存在同名非目录，无法用目录覆盖, src_path=%s, dst_path=%s: %w", srcPath, dstPath, ErrPathExist)
			}
			if !entryInfo.IsDir() && targetInfo.IsDir() {
				return fmt.Errorf("目标已存在同名目录，无法用文件或链接覆盖, src_path=%s, dst_path=%s: %w", srcPath, dstPath, ErrPathExist)
			}
		} else if !errors.Is(targetErr, os.ErrNotExist) {
			return fmt.Errorf("检查目标条目失败, dst_path=%s: %w", dstPath, targetErr)
		}

		switch {
		case entryInfo.Mode()&os.ModeSymlink != 0:
			if err := copySymlink(ctx, srcPath, dstPath); err != nil {
				return fmt.Errorf("复制符号链接失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		case entryInfo.IsDir():
			if err := copyDir(ctx, srcPath, dstPath, true, depth+1); err != nil {
				return fmt.Errorf("复制子目录失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		case entryInfo.Mode().IsRegular():
			if err := CopyFile(ctx, srcPath, dstPath); err != nil {
				return fmt.Errorf("复制文件失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		default:
			return fmt.Errorf("不支持的文件类型, src_path=%s, mode=%s", srcPath, entryInfo.Mode())
		}
	}

	if created {
		if err := os.Chmod(dest, srcInfo.Mode().Perm()); err != nil {
			return fmt.Errorf("恢复目录权限失败, dest=%s: %w", dest, err)
		}
		if err := os.Chtimes(dest, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
			return fmt.Errorf("设置目录时间失败, dest=%s: %w", dest, err)
		}
	}
	return nil
}

// SyncNewFiles 同步文件或目录树，目标存在同名条目时跳过，不存在时复制。
// 复制新文件使用 O_EXCL/硬链接，因此并发创建的同名文件也不会被覆盖。
// 如果本次调用新建了目标，失败时会删除该目标；目标原本存在时只保留已经
// 成功复制的条目（与 CopyDir 一致）。
//
// copyContents 的语义与 CopyDir 相同。源本身不能是符号链接；目标位于源
// 内部时返回 ErrDestinationInsideSource；目录层级上限与 CopyDir 相同。
func SyncNewFiles(ctx context.Context, src, dst string, copyContents bool) error {
	return syncNewFiles(ctx, src, dst, copyContents, 0)
}

func syncNewFiles(ctx context.Context, src, dst string, copyContents bool, depth int) (retErr error) {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if depth > maxCopyDepth {
		return fmt.Errorf("同步目录层级超过上限 %d, src=%s", maxCopyDepth, src)
	}
	if err := ValidatePath(ctx, src); err != nil {
		return fmt.Errorf("源路径校验失败: %w", err)
	}
	if err := ValidatePath(ctx, dst); err != nil {
		return fmt.Errorf("目标路径校验失败: %w", err)
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("获取源路径信息失败, src=%s: %w", src, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("源路径不能是符号链接, src=%s", src)
	}

	if !srcInfo.IsDir() {
		if !srcInfo.Mode().IsRegular() {
			return fmt.Errorf("源路径不是普通文件，无法同步, src=%s, mode=%s", src, srcInfo.Mode())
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
			return fmt.Errorf("检查目标路径失败, dst=%s: %w", target, statErr)
		}
		if _, err := os.Lstat(target); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("检查目标文件失败, dst_path=%s: %w", target, err)
		}
		if err := copyFile(ctx, src, target, false); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil
			}
			return err
		}
		return nil
	}

	dst = cleanPath(dst)
	dest := dst
	if !copyContents {
		dstInfo, statErr := os.Lstat(dst)
		switch {
		case statErr == nil:
			if dstInfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("目标路径不能是符号链接, dst=%s", dst)
			}
			if os.SameFile(srcInfo, dstInfo) {
				return nil
			}
			if dstInfo.IsDir() {
				dest = filepath.Join(dst, filepath.Base(src))
			}
		case !errors.Is(statErr, os.ErrNotExist):
			return fmt.Errorf("检查目标路径失败, dst=%s: %w", dst, statErr)
		}
	}

	if err := ensureNotWithinSource(src, dest); err != nil {
		return err
	}

	created := false
	destInfo, statErr := os.Lstat(dest)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		created = true
	case statErr != nil:
		return fmt.Errorf("检查目标目录失败, dest=%s: %w", dest, statErr)
	case destInfo.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("目标路径不能是符号链接, dest=%s", dest)
	}

	if created {
		// 仅清理本次调用新建的目标；已存在目标中的条目可能属于用户。
		defer func() {
			if retErr != nil && filepath.Dir(dest) != dest {
				_ = os.RemoveAll(dest)
			}
		}()
	}
	mkdirPerm := srcInfo.Mode().Perm()
	if created {
		// 先保留属主写/执行权限，复制子项后再恢复源目录权限。
		mkdirPerm |= 0o700
	}
	if err := MkdirAll(ctx, dest, mkdirPerm); err != nil {
		return fmt.Errorf("创建目标目录失败, dest=%s: %w", dest, err)
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("读取源目录条目失败, src=%s: %w", src, err)
	}

	for _, entry := range entries {
		if err := checkContext(ctx); err != nil {
			return err
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dest, entry.Name())

		entryInfo, err := entry.Info()
		if err != nil {
			return fmt.Errorf("获取条目信息失败, entry_name=%s: %w", entry.Name(), err)
		}

		switch {
		case entryInfo.Mode()&os.ModeSymlink != 0:
			if _, err := os.Lstat(dstPath); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查目标路径失败, dst_path=%s: %w", dstPath, err)
			}
			if err := copySymlink(ctx, srcPath, dstPath); err != nil {
				return fmt.Errorf("同步符号链接失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		case entryInfo.IsDir():
			if err := syncNewFiles(ctx, srcPath, dstPath, true, depth+1); err != nil {
				return fmt.Errorf("同步子目录失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		case entryInfo.Mode().IsRegular():
			if _, err := os.Lstat(dstPath); err == nil {
				continue
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("检查目标文件失败, dst_path=%s: %w", dstPath, err)
			}
			if err := copyFile(ctx, srcPath, dstPath, false); err != nil {
				if errors.Is(err, os.ErrExist) {
					continue
				}
				return fmt.Errorf("复制新文件失败, src_path=%s, dst_path=%s: %w", srcPath, dstPath, err)
			}
		default:
			return fmt.Errorf("不支持的文件类型, src_path=%s, mode=%s", srcPath, entryInfo.Mode())
		}
	}

	if created {
		if err := os.Chmod(dest, srcInfo.Mode().Perm()); err != nil {
			return fmt.Errorf("恢复目录权限失败, dest=%s: %w", dest, err)
		}
		if err := os.Chtimes(dest, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
			return fmt.Errorf("设置目录时间失败, dest=%s: %w", dest, err)
		}
	}
	return nil
}
