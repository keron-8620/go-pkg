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

// ErrPathExist 表示目标路径已存在但不是目录。
var ErrPathExist = errors.New("路径已存在")

// ErrDestinationInsideSource 表示目标路径位于源路径内部，继续操作会造成无限递归。
var ErrDestinationInsideSource = errors.New("目标路径位于源路径内部")

// checkContext 统一处理上下文取消，保留 context.Canceled /
// context.DeadlineExceeded 的 errors.Is 语义。
func checkContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("上下文已取消: %w", err)
	}
	return nil
}

// ValidatePath 校验路径非空，并拒绝可能逃出当前目录的父目录引用。
//
// 本函数只拒绝真正的相对逃逸：清理路径后仍为 ".." 或以 "../" 开头。
// 类似 "a/../b" 的路径会被规范化为 "b"，属于合法路径；
// 绝对路径中的 ".." 不会越过根目录，同样允许。
func ValidatePath(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(filePath) == "" {
		return errors.New("路径不能为空")
	}
	if strings.ContainsRune(filePath, '\x00') {
		return errors.New("路径包含非法字符")
	}
	cleaned := cleanPath(filePath)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return errors.New("路径包含不安全的父目录引用")
	}
	return nil
}

// GetFileInfo 获取路径信息，不跟随末尾的符号链接。
//
// 该行为与包内其他函数一致（例如复制、删除与安全路径检查均使用 Lstat），
// 调用方如需跟随链接，请自行使用 os.Stat。
func GetFileInfo(ctx context.Context, filePath string) (os.FileInfo, error) {
	if err := ValidatePath(ctx, filePath); err != nil {
		return nil, fmt.Errorf("路径校验失败, filepath=%s: %w", filePath, err)
	}

	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("路径不存在, filepath=%s: %w", filePath, err)
		}
		return nil, fmt.Errorf("获取路径信息失败, filepath=%s: %w", filePath, err)
	}
	return info, nil
}

// EnsureParentDir 确保目标路径的所有父目录存在，权限固定为 0755。
//
// 该函数采用 os.MkdirAll 语义：父目录路径中的符号链接会被跟随。
// 这与 Mkdir/MkdirAll 不同（后者拒绝最终路径是符号链接），因为“目标文件的
// 父目录”通常是调用方提供的、已经存在的逻辑路径（例如 /srv/www/current），
// 强制要求它是真实目录会破坏常见的符号链接部署方式。
func EnsureParentDir(ctx context.Context, dstPath string) error {
	if err := ValidatePath(ctx, dstPath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}
	dir := filepath.Dir(cleanPath(dstPath))
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- 父目录权限按 API 固定为 0755
		return fmt.Errorf("创建父目录失败, parent_dir=%s: %w", dir, err)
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

// sameResolvedPath 判断两个路径解析符号链接后是否指向同一路径。
// 用于识别“通过符号链接指向自身的自复制/自移动”，避免把链接本身替换成
// 普通文件。路径不存在或无法解析时返回 false。
func sameResolvedPath(a, b string) bool {
	return normalizeForCompare(resolvedPath(a)) == normalizeForCompare(resolvedPath(b))
}

// ensureNotWithinSource 在复制/移动目录前阻止“目标位于源内部”的无界递归。
func ensureNotWithinSource(src, dst string) error {
	srcResolved := resolvedPath(src)
	dstResolved := resolvedPath(dst)
	if samePath(srcResolved, dstResolved) || isPathWithin(srcResolved, dstResolved) {
		return fmt.Errorf(
			"安全检查失败, src=%s, dst=%s: %w",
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
