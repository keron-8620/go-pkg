//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Remove 删除文件或空目录。路径不存在 → 返回 nil；目录非空 → 返回错误。
// 使用 Lstat，因此悬空符号链接也会被删除。
func Remove(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}
	filePath = cleanPath(filePath)

	if _, err := os.Lstat(filePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("检查路径状态失败, filepath=%s: %w", filePath, err)
	}
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("删除文件/空目录失败, filepath=%s: %w", filePath, err)
	}
	return nil
}

// RemoveAll 删除路径及其所有子项（递归删除）。路径不存在 → 返回 nil。
// 删除过程中会响应上下文取消；符号链接只删除链接本身，不跟随目标。
func RemoveAll(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}
	cleaned := cleanPath(filePath)
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return fmt.Errorf("解析绝对路径失败, filepath=%s: %w", cleaned, err)
	}
	if filepath.Dir(abs) == abs {
		return fmt.Errorf("安全检查失败, 拒绝递归删除根目录, abs_path=%s", abs)
	}
	if cwd, cwdErr := os.Getwd(); cwdErr == nil && samePath(abs, cwd) {
		return fmt.Errorf("安全检查失败, 拒绝递归删除当前工作目录, abs_path=%s", abs)
	}
	if err := removeAll(ctx, cleaned); err != nil {
		return fmt.Errorf("递归删除路径失败, filepath=%s: %w", cleaned, err)
	}
	return nil
}

func removeAll(ctx context.Context, filePath string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("上下文已取消: %w", err)
	}
	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("检查路径状态失败, filepath=%s: %w", filePath, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(filePath); err != nil {
			return fmt.Errorf("删除路径失败, filepath=%s: %w", filePath, err)
		}
		return nil
	}

	entries, err := os.ReadDir(filePath)
	if err != nil {
		return fmt.Errorf("读取目录条目失败, dirpath=%s: %w", filePath, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("上下文已取消: %w", err)
		}
		if err := removeAll(ctx, filepath.Join(filePath, entry.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("删除目录失败, dirpath=%s: %w", filePath, err)
	}
	return nil
}

// SafeRemoveAll 安全删除路径（防止误删系统/关键目录）。
//
// 检查项:
//  1. 拒绝卷根目录和系统核心路径及其子树；
//  2. 拒绝删除当前工作目录或其父目录；
//  3. 解析父目录中的符号链接后再做判断，避免通过 symlink 绕过保护；
//  4. 路径本身是符号链接时只删除链接，不删除链接目标。
func SafeRemoveAll(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}

	absPath, err := filepath.Abs(cleanPath(filePath))
	if err != nil {
		return fmt.Errorf("解析绝对路径失败, filepath=%s: %w", filePath, err)
	}

	// 解析父目录中的符号链接；最终组件本身如果是链接，只删链接，因此不解析它。
	// 后续检查与实际删除都使用解析后的路径，避免“检查的是 A、删的是 B”。
	checkPath := absPath
	if resolvedParent, evalErr := filepath.EvalSymlinks(filepath.Dir(absPath)); evalErr == nil {
		checkPath = filepath.Join(resolvedParent, filepath.Base(absPath))
	}
	if err := rejectUnsafeRemovePath(checkPath); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取当前工作目录失败: %w", err)
	}
	if resolvedCwd, evalErr := filepath.EvalSymlinks(cwd); evalErr == nil {
		cwd = resolvedCwd
	}
	if samePath(checkPath, cwd) {
		return fmt.Errorf("安全检查失败, 禁止删除当前工作目录, abs_path=%s, cwd=%s", checkPath, cwd)
	}
	if isPathWithin(checkPath, cwd) {
		return fmt.Errorf("安全检查失败, 禁止删除当前工作目录的父目录, abs_path=%s, cwd=%s", checkPath, cwd)
	}

	if _, err := os.Lstat(checkPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("检查路径状态失败, filepath=%s: %w", checkPath, err)
	}

	return RemoveAll(ctx, checkPath)
}

// 注意：SafeRemoveAll 是“防止误删”的最佳努力（best-effort），不是抵御
// 并发符号链接替换的安全边界。检查与删除之间仍存在 TOCTOU 窗口。
func rejectUnsafeRemovePath(absPath string) error {
	return rejectUnsafeRemovePathFor(absPath, runtime.GOOS)
}

func rejectUnsafeRemovePathFor(absPath, goos string) error {
	if filepath.Dir(absPath) == absPath {
		return fmt.Errorf("安全检查失败, 禁止删除系统核心路径, abs_path=%s", absPath)
	}

	exact, trees := protectedPathsFor(goos)
	compare := func(p string) string { return normalizeForCompareFor(p, goos) }
	checked := compare(absPath)
	for _, p := range exact {
		if samePath(checked, compare(p)) {
			return fmt.Errorf("安全检查失败, 禁止删除系统核心路径, abs_path=%s", absPath)
		}
	}
	for _, p := range trees {
		if samePath(checked, compare(p)) || isPathWithin(compare(p), checked) {
			return fmt.Errorf("安全检查失败, 禁止删除系统路径子目录, abs_path=%s, unsafe_parent=%s", absPath, p)
		}
	}
	return nil
}

// protectedPathsFor 按目标操作系统返回保护路径，便于测试 darwin 列表。
// 本包只支持类 Unix 系统（Linux/macOS/BSD），因此不再维护 Windows 路径。
func protectedPathsFor(goos string) (exact, trees []string) {
	switch goos {
	case "darwin":
		// macOS 的系统目录不在 Linux 列表中：/System、/Library、/Applications、
		// /Users、/Volumes 等必须保护。/var 与 /private 不做整棵树保护，否则会
		// 误伤 /var/folders 下的系统临时目录；改为保护其敏感子目录。
		darwinTrees := []string{
			"/System", "/Library", "/Applications", "/Users", "/Volumes",
			"/cores", "/bin", "/sbin", "/usr", "/etc", "/dev",
			"/private/etc", "/private/var/root", "/private/var/db",
			"/private/var/audit", "/private/var/log", "/private/var/spool",
			"/private/var/empty", "/private/var/run", "/private/var/at",
			"/private/var/cron", "/private/var/yp",
		}
		exact = []string{"/", "/var", "/private", "/private/var", "/tmp", "/private/tmp"}
		return compactPaths(exact), compactPaths(darwinTrees)
	default:
		unixTrees := []string{
			"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64",
			"/proc", "/run", "/sbin", "/sys", "/usr", "/var",
			// 用户主目录、应用与数据目录按整棵子树保护：删除 /root/.ssh、
			// /home/<user>、/opt/<app>、/srv/<data> 的破坏性不亚于系统目录。
			"/home", "/root", "/opt", "/srv",
		}
		unixExact := append([]string{
			"/", "/media", "/mnt", "/tmp",
		}, unixTrees...)
		return compactPaths(unixExact), compactPaths(unixTrees)
	}
}

func compactPaths(paths []string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		cleaned := normalizeForCompare(p)
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, p)
	}
	return out
}

// RemoveEmptyDir 仅删除空目录。路径不存在 → 返回 nil；非目录或非空 → 返回错误。
func RemoveEmptyDir(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return fmt.Errorf("路径校验失败: %w", err)
	}
	filePath = cleanPath(filePath)

	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("获取路径信息失败, filepath=%s: %w", filePath, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("路径不是目录，无法删除空目录, filepath=%s", filePath)
	}
	entries, err := os.ReadDir(filePath)
	if err != nil {
		return fmt.Errorf("读取目录条目失败, filepath=%s: %w", filePath, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("删除空目录失败（可能目录非空）, filepath=%s", filePath)
	}
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("删除空目录失败（可能目录非空）, filepath=%s: %w", filePath, err)
	}
	return nil
}
