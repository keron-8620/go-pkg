package fileutils

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"emperror.dev/errors"
)

// ErrPathExist 表示目标路径已存在但不是目录。
var ErrPathExist = errors.New("路径已存在")

// ErrDestinationInsideSource 表示目标路径位于源路径内部，继续操作会造成无限递归。
var ErrDestinationInsideSource = errors.New("目标路径位于源路径内部")

// checkContext 统一处理上下文取消，保留 context.Canceled /
// context.DeadlineExceeded 的 errors.Is 语义。
func checkContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.WrapIf(err, "上下文已取消")
	}
	return nil
}

// ValidatePath 校验路径非空，并拒绝包含 ".." 的路径元素。
//
// 与旧实现不同，本函数不会因为尾部分隔符、"."、重复分隔符或
// Windows 正斜杠而拒绝合法路径；它只拒绝真正的父目录引用。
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
	for _, part := range pathElements(filePath) {
		if part == ".." {
			return errors.New("路径包含不安全的父目录引用")
		}
	}
	return nil
}

// pathElements 按当前系统的分隔符拆分路径。Windows 同时接受 "/" 和 "\\"。
func pathElements(filePath string) []string {
	return strings.FieldsFunc(filePath, func(r rune) bool {
		if r == '/' {
			return true
		}
		return runtime.GOOS == "windows" && r == '\\'
	})
}

// GetFileInfo 获取文件信息，封装通用错误。
func GetFileInfo(ctx context.Context, filePath string) (os.FileInfo, error) {
	if err := ValidatePath(ctx, filePath); err != nil {
		return nil, errors.WithMessagef(err, "路径校验失败, filepath=%s", filePath)
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.WithMessagef(err, "路径不存在, filepath=%s", filePath)
		}
		return nil, errors.WithMessagef(err, "获取路径信息失败, filepath=%s", filePath)
	}
	return info, nil
}

// IsSameFile 检查两个路径是否指向同一个文件/目录。
func IsSameFile(srcInfo, dstInfo os.FileInfo) bool {
	return os.SameFile(srcInfo, dstInfo)
}

// EnsureParentDir 确保目标路径的所有父目录存在，权限默认 0755。
func EnsureParentDir(ctx context.Context, dstPath string, perm ...os.FileMode) error {
	if err := ValidatePath(ctx, dstPath); err != nil {
		return errors.WithMessage(err, "路径校验失败")
	}
	p := os.FileMode(0o755)
	if len(perm) > 0 {
		p = perm[0]
	}
	dir := filepath.Dir(CleanPath(dstPath))
	if err := MkdirAll(ctx, dir, p); err != nil {
		return errors.WithMessagef(err, "创建父目录失败, parent_dir=%s", dir)
	}
	return nil
}

// CleanPath 清理路径（去除冗余分隔符、解析相对路径）。
func CleanPath(filePath string) string {
	return filepath.Clean(filepath.FromSlash(filePath))
}

// resolvedPath 尽量解析路径中的符号链接。路径末端不存在时，解析其已存在的父目录
// 后再拼接文件名，避免 EvalSymlinks 因目标不存在而整体失败。
func resolvedPath(filePath string) (string, error) {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return resolved, nil
	}
	parent := filepath.Dir(abs)
	if parent == abs {
		return abs, nil
	}
	resolvedParent, parentErr := resolvedPath(parent)
	if parentErr != nil {
		return abs, nil
	}
	return filepath.Join(resolvedParent, filepath.Base(abs)), nil
}

func normalizeForCompare(filePath string) string {
	cleaned := filepath.Clean(filePath)
	if runtime.GOOS == "windows" {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

// isPathWithin 判断 child 是否位于 parent 内部（不含 parent 本身）。
func isPathWithin(parent, child string) bool {
	p, err := filepath.Abs(parent)
	if err != nil {
		return false
	}
	c, err := filepath.Abs(child)
	if err != nil {
		return false
	}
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
	aa, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return normalizeForCompare(aa) == normalizeForCompare(bb)
}

// ensureNotWithinSource 在复制/移动目录前阻止“目标位于源内部”的无界递归。
func ensureNotWithinSource(src, dst string) error {
	srcResolved, err := resolvedPath(src)
	if err != nil {
		srcResolved = CleanPath(src)
	}
	dstResolved, err := resolvedPath(dst)
	if err != nil {
		dstResolved = CleanPath(dst)
	}
	if samePath(srcResolved, dstResolved) || isPathWithin(srcResolved, dstResolved) {
		return errors.WithMessagef(
			ErrDestinationInsideSource,
			"安全检查失败, src=%s, dst=%s",
			srcResolved,
			dstResolved,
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
