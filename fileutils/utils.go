//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// maxTreeDepth 是目录树操作（复制、同步、列举）允许的最大递归深度。
// 超深目录树通常意味着符号链接环或异常结构，统一上限可避免栈溢出。
const maxTreeDepth = 100

// checkContext 统一处理上下文取消，保留 context.Canceled /
// context.DeadlineExceeded 的 errors.Is 语义。
func checkContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context error: %w", err)
	}
	return nil
}

// ValidatePath 校验路径非空，并拒绝可能逃出当前目录的父目录引用。
//
// 本函数只拒绝真正的相对逃逸：清理路径后仍为 ".." 或以 "../" 开头。
// 类似 "a/../b" 的路径会被规范化为 "b"，属于合法路径；
// 绝对路径中的 ".." 不会越过根目录，同样允许。
func ValidatePath(filePath string) error {
	if strings.TrimSpace(filePath) == "" {
		return errors.New("path cannot be empty")
	}
	if strings.ContainsRune(filePath, '\x00') {
		return errors.New("path contains a NUL byte")
	}
	cleaned := cleanPath(filePath)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return errors.New("path contains an unsafe parent reference")
	}
	return nil
}

// GetFileInfo 获取路径信息，不跟随末尾的符号链接。
//
// 该行为与包内其他函数一致（例如复制、删除与安全路径检查均使用 Lstat），
// 调用方如需跟随链接，请自行使用 os.Stat。
func GetFileInfo(filePath string) (os.FileInfo, error) {
	if err := ValidatePath(filePath); err != nil {
		return nil, fmt.Errorf("path validation failed, filepath=%s: %w", filePath, err)
	}

	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("path not found, filepath=%s: %w", filePath, err)
		}
		return nil, fmt.Errorf("stat path, filepath=%s: %w", filePath, err)
	}
	return info, nil
}

// EnsureParentDir 确保目标路径的所有父目录存在，权限固定为 0755。
//
// 该函数采用 os.MkdirAll 语义：父目录路径中的符号链接会被跟随。
// 这与 Mkdir/MkdirAll 不同（后者拒绝最终路径是符号链接），因为“目标文件的
// 父目录”通常是调用方提供的、已经存在的逻辑路径（例如 /srv/www/current），
// 强制要求它是真实目录会破坏常见的符号链接部署方式。
func EnsureParentDir(dstPath string) error {
	if err := ValidatePath(dstPath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}
	dir := filepath.Dir(cleanPath(dstPath))
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- 父目录权限按 API 固定为 0755
		return fmt.Errorf("create parent directory, parent_dir=%s: %w", dir, err)
	}
	return nil
}

// cleanPath 清理路径（去除冗余分隔符、解析相对路径）。
func cleanPath(filePath string) string {
	return filepath.Clean(filepath.FromSlash(filePath))
}

// resolvedPath 尽量解析路径中的符号链接。路径末端不存在时，解析其已存在的父目录
// 后再拼接文件名，避免 EvalSymlinks 因目标不存在而整体失败。
func resolvedPath(filePath string) string {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		return cleanPath(filePath)
	}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return resolved
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs
	}
	return filepath.Join(resolvedPath(parent), filepath.Base(abs))
}

// normalizeForCompare 返回用于路径比较的规范形式。
//
// macOS 的默认文件系统（APFS/HFS+）大小写不敏感，因此需要忽略大小写，
// 否则 /Users 与 /users 这类写法可以绕过受保护路径检查。
func normalizeForCompare(filePath string) string {
	return normalizeForCompareFor(filePath, runtime.GOOS)
}

// normalizeForCompareFor 按目标操作系统规范化路径，便于在 Linux 上测试
// darwin 的大小写不敏感保护逻辑。
func normalizeForCompareFor(filePath, goos string) string {
	cleaned := filepath.Clean(filePath)
	if goos == "darwin" {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

// isPathWithin 判断 child 是否位于 parent 内部（不含 parent 本身）。
func isPathWithin(parent, child string) bool {
	p, _ := filepath.Abs(parent)
	c, _ := filepath.Abs(child)
	rel, err := filepath.Rel(normalizeForCompare(p), normalizeForCompare(c))
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func samePath(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return normalizeForCompare(aa) == normalizeForCompare(bb)
}

// samePathExact 与 samePath 类似，但按字节比较路径，不做大小写折叠。
//
// 复制/移动的 no-op 判断必须使用它：在大小写敏感的文件系统上 A 与 a 是
// 两个不同路径，按 darwin 习惯折叠会误判为同一路径而跳过复制。
func samePathExact(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return filepath.Clean(aa) == filepath.Clean(bb)
}

// sameResolvedPath 判断两个路径解析符号链接后是否指向同一路径。
// 用于识别“通过符号链接指向自身的自复制/自移动”，避免把链接本身替换成
// 普通文件。路径不存在或无法解析时返回 false。
//
// 这里使用大小写敏感的 samePathExact：大小写不敏感文件系统上的同一路径
// 别名需要调用方用 os.SameFile（设备号 + inode）判断，本函数只比较解析后
// 的路径字符串。
func sameResolvedPath(a, b string) bool {
	return samePathExact(resolvedPath(a), resolvedPath(b))
}

// resolvedRenameDest 返回 rename(2) 实际使用的目标路径形式：只解析父目录中
// 的符号链接，不跟随最终组件。最终组件会被 rename 替换，而不是写入其
// 链接目标，因此不能对它调用 EvalSymlinks。
func resolvedRenameDest(dst string) string {
	abs, err := filepath.Abs(cleanPath(dst))
	if err != nil {
		return cleanPath(dst)
	}
	if resolvedParent, evalErr := filepath.EvalSymlinks(filepath.Dir(abs)); evalErr == nil {
		return filepath.Join(resolvedParent, filepath.Base(abs))
	}
	// 父目录尚不存在时，resolvedPath 会解析最深的已存在祖先；此时目标
	// 必然不存在，不会覆盖任何已有数据。
	return resolvedPath(abs)
}

// ensureNotWithinSource 在复制/移动目录前阻止“目标位于源内部”的无界递归。
func ensureNotWithinSource(src, dst string) error {
	srcResolved := resolvedPath(src)
	dstResolved := resolvedPath(dst)
	if samePath(srcResolved, dstResolved) || isPathWithin(srcResolved, dstResolved) {
		return fmt.Errorf(
			"safety check failed, src=%s, dst=%s: %w",
			srcResolved,
			dstResolved,
			ErrDestinationInsideSource,
		)
	}
	return nil
}

// ctxReader 在每次 Read 前检查上下文，使长耗时复制能够响应取消。
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
