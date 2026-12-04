//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Move 将文件或目录从源路径移动到目标路径。
//
// 目标是已存在目录时移动到该目录下；否则重命名为目标路径。只有真正的
// 跨文件系统错误才会降级为“复制 + 删除”，权限等错误会原样返回，避免把
// 失败误报成跨设备问题。降级过程直接在目标位置写入，不会留下额外的临时
// 文件，也不会删除调用方已有的同名 ".tmp" 文件。
//
// 跨文件系统移动分为“写入目标”和“删除源”两步。若目标已经写入成功而删除
// 源失败，函数会返回错误，但源路径仍然存在（目标也已存在），调用方需要按
// “部分成功”处理，不能假设失败后源目标都保持原样。跨文件系统移动同样不会
// 保留属主/属组、ACL、xattr、setuid/setgid 位、硬链接关系与稀疏文件。
//
// 源本身是符号链接时，移动的是链接本身；若解析后的链接目标与目标路径
// （按 rename 语义解析父目录符号链接，不跟随最终组件）相同，函数会拒绝
// 移动，避免用链接覆盖并摧毁链接目标。
//
// 跨文件系统的目录复制会对每个文件执行 fsync；大批量移动时可用
// MoveWithOptions + CopyOptions{NoSync: true} 跳过 fsync 以提升吞吐。
//
// 示例:
//
//	Move(context.Background(), "/tmp/src.txt", "/tmp/dst.txt") // 重命名
//	Move(context.Background(), "/tmp/src.txt", "/tmp/dir/")    // 移动到目录
//	Move(context.Background(), "/tmp/src", "/tmp/dst")         // 移动目录
func Move(ctx context.Context, src, dst string) error {
	return MoveWithOptions(ctx, src, dst, CopyOptions{})
}

// MoveWithOptions 与 Move 相同，但允许控制持久化行为。NoSync 只影响跨文件
// 系统降级路径中的 fsync 与目录同步；同一文件系统内的 rename 本身就是原子
// 操作。
func MoveWithOptions(ctx context.Context, src, dst string, opts CopyOptions) error {
	if err := checkContext(ctx); err != nil {
		return err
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

	dst = cleanPath(dst)
	dstInfo, dstErr := os.Lstat(dst)
	if dstErr == nil {
		if os.SameFile(srcInfo, dstInfo) {
			return nil
		}
		if dstInfo.IsDir() {
			dst = filepath.Join(dst, filepath.Base(src))
			if joinedInfo, joinErr := os.Lstat(dst); joinErr == nil {
				if os.SameFile(srcInfo, joinedInfo) {
					return nil
				}
			} else if !errors.Is(joinErr, os.ErrNotExist) {
				return fmt.Errorf("inspect destination path, dst=%s: %w", dst, joinErr)
			}
		}
	} else if !errors.Is(dstErr, os.ErrNotExist) {
		return fmt.Errorf("inspect destination path, dst=%s: %w", dst, dstErr)
	}

	if srcInfo.IsDir() {
		if err := ensureNotWithinSource(src, dst); err != nil {
			return err
		}
	} else if srcInfo.Mode()&os.ModeSymlink != 0 {
		// 防止 Move(link, target) 把链接重命名到自己的目标路径上，
		// 从而用链接覆盖并摧毁目标文件。
		//
		// dst 必须按 rename(2) 的语义解析：父目录中的符号链接会被跟随
		// （例如 alias -> target 时 alias/f.txt 就是 target/f.txt），但
		// 最终组件不会。旧实现只对 dst 做字面比较，因此会漏掉
		// Move(link, alias/f.txt) 这种经由父目录符号链接指向目标的情况。
		if resolved, evalErr := filepath.EvalSymlinks(src); evalErr == nil {
			if samePath(resolved, resolvedRenameDest(dst)) {
				return fmt.Errorf(
					"source symlink points at the destination, refusing to move, src=%s, dst=%s: %w",
					src,
					dst,
					ErrSymlink,
				)
			}
		}
	}
	if err := EnsureParentDir(dst); err != nil {
		return fmt.Errorf("ensure destination parent directory: %w", err)
	}

	renameErr := os.Rename(src, dst)
	if renameErr == nil {
		if opts.NoSync {
			return nil
		}
		return syncDir(filepath.Dir(dst))
	}
	// 只有真正的跨文件系统错误才降级；权限、共享冲突等错误原样返回。
	if !isCrossDevice(renameErr) {
		return fmt.Errorf("rename failed, src=%s, dst=%s: %w", src, dst, renameErr)
	}

	if srcInfo.IsDir() {
		return moveDirCrossDevice(ctx, src, dst, opts, srcInfo)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		return moveSymlinkCrossDevice(ctx, src, dst, opts)
	}
	return moveFileCrossDevice(ctx, src, dst, opts)
}

// moveDirCrossDevice 通过“复制到唯一临时目录 → 原子替换目标 → 删除源目录”
// 完成跨文件系统目录移动。
func moveDirCrossDevice(ctx context.Context, src, dst string, opts CopyOptions, srcInfo os.FileInfo) error {
	parent := filepath.Dir(dst)
	tempDst, err := os.MkdirTemp(parent, "."+filepath.Base(dst)+".move-*")
	if err != nil {
		return fmt.Errorf("create temporary move directory, parent=%s: %w", parent, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tempDst)
		}
	}()

	if err := CopyDirWithOptions(ctx, src, tempDst, true, opts); err != nil {
		return fmt.Errorf("cross-device copy directory: %w", err)
	}
	if opts.PreserveOwner {
		if err := copyOwnership(tempDst, srcInfo, true); err != nil {
			return err
		}
	}
	if opts.PreserveModeBits {
		if err := applyModeBits(tempDst, srcInfo); err != nil {
			return err
		}
	} else if err := os.Chmod(tempDst, srcInfo.Mode().Perm()); err != nil {
		return fmt.Errorf("restore moved directory permissions: %w", err)
	}
	if err := os.Chtimes(tempDst, srcInfo.ModTime(), srcInfo.ModTime()); err != nil {
		return fmt.Errorf("restore moved directory times: %w", err)
	}
	if err := replaceFile(tempDst, dst); err != nil {
		return fmt.Errorf("rename temporary directory: %w", err)
	}
	cleanup = false
	if err := RemoveAll(ctx, src); err != nil {
		return newJoinedError(fmt.Sprintf("destination written, but removing cross-device source directory failed: %v", err), ErrPartialMove, err)
	}
	if opts.NoSync {
		return nil
	}
	return syncDir(parent)
}

// moveSymlinkCrossDevice 通过原子创建临时链接 → 替换目标完成跨文件系统
// 符号链接移动，不会删除并重建目标两次。
func moveSymlinkCrossDevice(ctx context.Context, src, dst string, opts CopyOptions) error {
	linkTarget, err := os.Readlink(src)
	if err != nil {
		return fmt.Errorf("read source symlink, src=%s: %w", src, err)
	}
	linkInfo, statErr := os.Lstat(src)
	if statErr != nil {
		return fmt.Errorf("stat source symlink, src=%s: %w", src, statErr)
	}
	if err := replaceSymlink(linkTarget, dst); err != nil {
		return fmt.Errorf("cross-device move symlink: %w", err)
	}
	if err := applySymlinkMetadata(dst, linkInfo, opts); err != nil {
		return err
	}
	if err := Remove(src); err != nil {
		return newJoinedError(fmt.Sprintf("destination written, but removing cross-device source symlink failed: %v", err), ErrPartialMove, err)
	}
	if opts.NoSync {
		return nil
	}
	return syncDir(filepath.Dir(dst))
}

// moveFileCrossDevice 直接复制到目标路径（覆盖），再删除源文件；只写一次
// 数据，不会先写临时文件再复制一遍。
func moveFileCrossDevice(ctx context.Context, src, dst string, opts CopyOptions) error {
	if err := copyFileOpts(ctx, src, dst, true, opts); err != nil {
		return fmt.Errorf("cross-device copy file: %w", err)
	}
	if err := Remove(src); err != nil {
		return newJoinedError(fmt.Sprintf("destination written, but removing cross-device source file failed: %v", err), ErrPartialMove, err)
	}
	return nil
}
