//go:build unix

package fileutils

import (
	"context"
	"fmt"
	"io"
	"os"
	"syscall"
)

// fileKey 唯一标识一个 inode，用于在同一棵复制树内保留硬链接关系。
type fileKey struct {
	dev uint64
	ino uint64
}

// statInfo 返回 Unix 平台的 syscall.Stat_t；无法取得时返回 nil。
func statInfo(info os.FileInfo) *syscall.Stat_t {
	if info == nil {
		return nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return st
}

// fileKeyOf 返回文件对应的设备号 / inode。
func fileKeyOf(info os.FileInfo) (fileKey, bool) {
	st := statInfo(info)
	if st == nil {
		return fileKey{}, false
	}
	return fileKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

// linkCount 返回文件的硬链接数量。
func linkCount(info os.FileInfo) uint64 {
	st := statInfo(info)
	if st == nil {
		return 1
	}
	return uint64(st.Nlink)
}

// chownIDs 把 stat 中的 uid/gid 转为 os.Chown 接受的 int。32 位平台上
// 超过 MaxInt 的值会被 int 转换成语义为“不修改”的 -1，这里显式报错，
// 避免属主/属组静默保留错误值。
func chownIDs(st *syscall.Stat_t) (int, int, error) {
	maxInt := uint64(^uint(0) >> 1)
	if uint64(st.Uid) > maxInt || uint64(st.Gid) > maxInt {
		return 0, 0, fmt.Errorf("uid/gid out of range for this platform: uid=%d gid=%d", st.Uid, st.Gid)
	}
	return int(st.Uid), int(st.Gid), nil
}

// copyOwnership 把 info 的属主/属组应用到 dst。
// follow 为 true 时使用 chown（跟随符号链接），false 时使用 lchown。
func copyOwnership(dst string, info os.FileInfo, follow bool) error {
	st := statInfo(info)
	if st == nil {
		return nil
	}
	uid, gid, convErr := chownIDs(st)
	if convErr != nil {
		return fmt.Errorf("preserve owner, dst=%s: %w", dst, convErr)
	}
	var err error
	if follow {
		err = os.Chown(dst, uid, gid)
	} else {
		err = os.Lchown(dst, uid, gid)
	}
	if err != nil {
		return fmt.Errorf("preserve owner, dst=%s: %w", dst, err)
	}
	return nil
}

// applyModeBits 应用完整的权限位，包括 setuid/setgid/sticky。
// 注意 chown 会清除 setuid/setgid，因此调用方必须先 chown 再 chmod。
func applyModeBits(dst string, info os.FileInfo) error {
	mode := info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	if err := os.Chmod(dst, mode); err != nil {
		return fmt.Errorf("preserve mode bits, dst=%s: %w", dst, err)
	}
	return nil
}

// applyFileMetadata 在目标文件落盘后应用可选的属主与特殊权限位。
func applyFileMetadata(dst string, info os.FileInfo, opts CopyOptions) error {
	if opts.PreserveOwner {
		if err := copyOwnership(dst, info, true); err != nil {
			return err
		}
	}
	if opts.PreserveModeBits {
		if err := applyModeBits(dst, info); err != nil {
			return err
		}
	}
	return nil
}

// applySymlinkMetadata 对符号链接本身应用可选的属主（lchown）。
// 符号链接的时间无法通过可移植的 os API 修改（os.Chtimes 会跟随链接），
// 因此这里只处理属主；符号链接自身的 mtime 不保证保留。
func applySymlinkMetadata(dst string, info os.FileInfo, opts CopyOptions) error {
	if opts.PreserveOwner {
		return copyOwnership(dst, info, false)
	}
	return nil
}

// copyFileContent 把 src 的内容写入 dst，并在每次读取前检查 ctx，
// 使单文件的大块复制也能在中途响应取消。
func copyFileContent(ctx context.Context, dst io.Writer, src io.Reader) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	buffer := make([]byte, 64*1024)
	if _, err := io.CopyBuffer(dst, ctxReader{ctx: ctx, r: src}, buffer); err != nil {
		return fmt.Errorf("copy file contents: %w", err)
	}
	return nil
}

// copyFileData 把 src 的内容写入 dst；opts.Sparse 时优先尝试稀疏复制。
func copyFileData(ctx context.Context, dst, src *os.File, opts CopyOptions) error {
	if opts.Sparse {
		done, err := copyFileSparse(ctx, dst, src)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if _, err := dst.Seek(0, 0); err != nil {
			return fmt.Errorf("rewind destination file after sparse fallback: %w", err)
		}
		if err := dst.Truncate(0); err != nil {
			return fmt.Errorf("truncate destination file after sparse fallback: %w", err)
		}
		if _, err := src.Seek(0, 0); err != nil {
			return fmt.Errorf("rewind source file after sparse fallback: %w", err)
		}
	}
	return copyFileContent(ctx, dst, src)
}
