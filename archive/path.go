package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// normalizeEntryName 把归档条目名归一化为干净的、以 "/" 分隔的相对路径。
//
// 拒绝空名称、NUL、绝对路径、Windows 卷名以及任何 ".." 分量。名称中的
// 反斜杠统一视为分隔符，避免在 Windows 上解压时被当作普通字符而绕过检查。
// 归档根目录条目（"."、"./"）返回空字符串，由调用方跳过。
func normalizeEntryName(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%w: empty entry name", ErrInvalidPath)
	}
	if strings.IndexByte(name, 0) >= 0 {
		return "", fmt.Errorf("%w: entry name contains NUL", ErrInvalidPath)
	}
	// Windows 归档可能使用反斜杠；在 Unix 上按分隔符处理会略微损失文件名
	// 保真度，但能保证同一份归档在所有平台上的行为一致且安全。
	normalized := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("%w: absolute entry name %q", ErrInvalidPath, name)
	}
	if filepath.VolumeName(name) != "" || filepath.VolumeName(normalized) != "" {
		return "", fmt.Errorf("%w: entry name has a volume prefix: %q", ErrInvalidPath, name)
	}
	if len(normalized) >= 2 && normalized[1] == ':' && isASCIILetter(normalized[0]) {
		return "", fmt.Errorf("%w: entry name has a volume prefix: %q", ErrInvalidPath, name)
	}
	// 拒绝任何 ".." 分量（包括 "a/../b" 这种清理后仍位于根内的写法），与
	// 文档承诺保持一致，避免同一份归档在不同实现中语义不同。
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: entry name contains %q: %q", ErrInvalidPath, "..", name)
		}
	}
	if runtime.GOOS == "windows" && insecureWindowsName(normalized) {
		return "", fmt.Errorf("%w: entry name is not safe on Windows: %q", ErrInvalidPath, name)
	}

	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == "/" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: entry name escapes the archive root: %q", ErrInvalidPath, name)
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: entry name escapes the archive root: %q", ErrInvalidPath, name)
		}
	}
	return cleaned, nil
}

// pathDepth 返回以 "/" 分隔路径的层级数。
func pathDepth(clean string) int {
	if clean == "" {
		return 0
	}
	return strings.Count(clean, "/") + 1
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// windowsReservedNames 是 Windows 上不能作为文件/目录名的设备名。
var windowsReservedNames = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {},
	"COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {},
	"LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

// insecureWindowsName 判断归一化后的条目名在 Windows 上是否会触发
// 备用数据流（内嵌冒号）、被系统静默截断（尾随点/空格）或解析为设备名。
// 该函数与运行平台无关，便于在所有平台上测试。
func insecureWindowsName(normalized string) bool {
	for _, segment := range strings.Split(normalized, "/") {
		if segment == "" {
			continue
		}
		if strings.Contains(segment, ":") {
			return true
		}
		if strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return true
		}
		base := segment
		if i := strings.IndexByte(base, '.'); i >= 0 {
			base = base[:i]
		}
		if _, ok := windowsReservedNames[strings.ToUpper(base)]; ok {
			return true
		}
	}
	return false
}

// secureJoin 把归一化后的相对路径拼接到根目录，并复核结果仍在根目录内。
func secureJoin(root, clean string) (string, error) {
	if clean == "" {
		return root, nil
	}
	joined := filepath.Join(root, filepath.FromSlash(clean))
	if !withinRoot(root, joined) {
		return "", fmt.Errorf("%w: %q escapes %q", ErrInvalidPath, clean, root)
	}
	return joined, nil
}

// withinRoot 判断 target 是否位于 root 之内（两者都会转为绝对路径比较）。
func withinRoot(root, target string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// createDirAllSecure 在 root 下逐段创建目录，任何一段已存在时都要求它是
// 真实目录而不是符号链接，从而避免把后续文件写出根目录。
func createDirAllSecure(root, rel string, mode os.FileMode) error {
	if rel == "" || rel == "." {
		return nil
	}
	current := root
	for _, segment := range strings.Split(rel, "/") {
		if segment == "" || segment == "." {
			continue
		}
		current = filepath.Join(current, segment)
		info, err := os.Lstat(current)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: path contains a symlink: %s", ErrSymlinkEscapesRoot, current)
			}
			if !info.IsDir() {
				return fmt.Errorf("%w: %s is not a directory", ErrInvalidPath, current)
			}
		case errors.Is(err, os.ErrNotExist):
			created := false
			if err := os.Mkdir(current, mode); err != nil {
				if !errors.Is(err, os.ErrExist) {
					return fmt.Errorf("archive: create directory %q: %w", current, err)
				}
				// 与并发创建竞争：重新校验，拒绝被符号链接顶替。
				info, statErr := os.Lstat(current)
				if statErr != nil {
					return fmt.Errorf("archive: lstat %q: %w", current, statErr)
				}
				if info.Mode()&os.ModeSymlink != 0 {
					return fmt.Errorf("%w: path contains a symlink: %s", ErrSymlinkEscapesRoot, current)
				}
				if !info.IsDir() {
					return fmt.Errorf("%w: %s is not a directory", ErrInvalidPath, current)
				}
			} else {
				created = true
			}
			// 只对本次创建的目录 chmod。若 Mkdir 竞争失败，目录由他人创建，
			// 再 chmod 会形成“先校验、后改权限”的 TOCTOU 窗口，可能放宽
			// 已被替换目录的权限。
			if created {
				// Mkdir 受 umask 影响，显式 chmod 以落实配置的权限。
				if err := os.Chmod(current, mode); err != nil {
					return fmt.Errorf("archive: chmod %q: %w", current, err)
				}
			}
		default:
			return fmt.Errorf("archive: lstat %q: %w", current, err)
		}
	}
	return nil
}

// ensureNoSymlinkParents 检查 rel 的所有父目录都是真实目录。用于硬链接
// 目标这类已经存在、但仍需确认没有被符号链接目录穿透的路径。
func ensureNoSymlinkParents(root, rel string) error {
	segments := strings.Split(rel, "/")
	if len(segments) <= 1 {
		return nil
	}
	current := root
	for _, segment := range segments[:len(segments)-1] {
		if segment == "" || segment == "." {
			continue
		}
		current = filepath.Join(current, segment)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("archive: lstat %q: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: path contains a symlink: %s", ErrSymlinkEscapesRoot, current)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: %s is not a directory", ErrInvalidPath, current)
		}
	}
	return nil
}

// maxSymlinkTarget 限制符号链接目标的最大长度（字节）。
const maxSymlinkTarget = 4096

// validateSymlinkTarget 校验归档中的符号链接目标：必须是相对路径，且与
// 条目自身位置拼接、清理后仍位于解压根目录内部。
func validateSymlinkTarget(entry, link string) error {
	if link == "" {
		return fmt.Errorf("%w: empty link target", ErrSymlinkEscapesRoot)
	}
	if len(link) > maxSymlinkTarget {
		return fmt.Errorf("%w: link target too long", ErrSymlinkEscapesRoot)
	}
	if strings.IndexByte(link, 0) >= 0 {
		return fmt.Errorf("%w: link target contains NUL", ErrSymlinkEscapesRoot)
	}
	normalized := strings.ReplaceAll(link, "\\", "/")
	if strings.HasPrefix(normalized, "/") || filepath.VolumeName(link) != "" {
		return fmt.Errorf("%w: absolute target %q", ErrSymlinkEscapesRoot, link)
	}
	if len(normalized) >= 2 && normalized[1] == ':' && isASCIILetter(normalized[0]) {
		return fmt.Errorf("%w: absolute target %q", ErrSymlinkEscapesRoot, link)
	}
	resolved := path.Clean(path.Join(path.Dir(entry), path.Clean(normalized)))
	if resolved == ".." || strings.HasPrefix(resolved, "../") || strings.HasPrefix(resolved, "/") {
		return fmt.Errorf("%w: %q", ErrSymlinkEscapesRoot, link)
	}
	return nil
}

// normalizeLinkTarget 把归档链接目标中的反斜杠统一为分隔符，并按当前平台
// 转换路径分隔符。validateSymlinkTarget 按分隔符语义校验目标，创建链接时
// 必须使用同一形式，否则会创建出指向字面反斜杠文件名的链接。
func normalizeLinkTarget(link string) string {
	return filepath.FromSlash(strings.ReplaceAll(link, "\\", "/"))
}

// contextReader 在每次读取前检查上下文，使大文件压缩也能及时响应取消。
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := checkContext(r.ctx); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// copyWithLimit 按块拷贝数据，定期检查上下文，并在超过 limit 时返回
// limitErr。缓冲区由调用方复用，避免每个条目都分配内存。
func copyWithLimit(ctx context.Context, dst io.Writer, src io.Reader, limit int64, buf []byte, limitErr error) (int64, error) {
	var written int64
	for {
		if err := checkContext(ctx); err != nil {
			return written, err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if limit > 0 && written+int64(n) > limit {
				return written, limitErr
			}
			nw, writeErr := dst.Write(buf[:n])
			written += int64(nw)
			if writeErr != nil {
				return written, writeErr
			}
			if nw != n {
				return written, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return written, nil
			}
			return written, readErr
		}
	}
}
