package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"emperror.dev/errors"
)

// Remove 删除文件或空目录。路径不存在 → 返回 nil；目录非空 → 返回错误。
// 使用 Lstat，因此悬空符号链接也会被删除。
func Remove(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return errors.WithMessage(err, "路径校验失败")
	}
	filePath = CleanPath(filePath)

	if _, err := os.Lstat(filePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.WithMessagef(err, "检查路径状态失败, filepath=%s", filePath)
	}
	if err := os.Remove(filePath); err != nil {
		return errors.WithMessagef(err, "删除文件/空目录失败, filepath=%s", filePath)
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
		return errors.WithMessage(err, "路径校验失败")
	}
	cleaned := CleanPath(filePath)
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return errors.WithMessagef(err, "解析绝对路径失败, filepath=%s", cleaned)
	}
	if filepath.Dir(abs) == abs {
		return errors.Errorf("安全检查失败, 拒绝递归删除根目录, abs_path=%s", abs)
	}
	if cwd, cwdErr := os.Getwd(); cwdErr == nil && samePath(abs, cwd) {
		return errors.Errorf("安全检查失败, 拒绝递归删除当前工作目录, abs_path=%s", abs)
	}
	if err := removeAll(ctx, cleaned); err != nil {
		return errors.WithMessagef(err, "递归删除路径失败, filepath=%s", cleaned)
	}
	return nil
}

func removeAll(ctx context.Context, filePath string) error {
	if err := ctx.Err(); err != nil {
		return errors.WrapIf(err, "上下文已取消")
	}
	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.WithMessagef(err, "检查路径状态失败, filepath=%s", filePath)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(filePath); err != nil {
			return errors.WithMessagef(err, "删除路径失败, filepath=%s", filePath)
		}
		return nil
	}

	entries, err := os.ReadDir(filePath)
	if err != nil {
		return errors.WithMessagef(err, "读取目录条目失败, dirpath=%s", filePath)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return errors.WrapIf(err, "上下文已取消")
		}
		if err := removeAll(ctx, filepath.Join(filePath, entry.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(filePath); err != nil {
		return errors.WithMessagef(err, "删除目录失败, dirpath=%s", filePath)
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
		return errors.WithMessage(err, "路径校验失败")
	}

	absPath, err := filepath.Abs(CleanPath(filePath))
	if err != nil {
		return errors.WithMessagef(err, "解析绝对路径失败, filepath=%s", filePath)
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
		return errors.WithMessage(err, "获取当前工作目录失败")
	}
	if resolvedCwd, evalErr := filepath.EvalSymlinks(cwd); evalErr == nil {
		cwd = resolvedCwd
	}
	if samePath(checkPath, cwd) {
		return errors.Errorf("安全检查失败, 禁止删除当前工作目录, abs_path=%s, cwd=%s", checkPath, cwd)
	}
	if isPathWithin(checkPath, cwd) {
		return errors.Errorf("安全检查失败, 禁止删除当前工作目录的父目录, abs_path=%s, cwd=%s", checkPath, cwd)
	}

	if _, err := os.Lstat(checkPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.WithMessagef(err, "检查路径状态失败, filepath=%s", checkPath)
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
		return errors.Errorf("安全检查失败, 禁止删除系统核心路径, abs_path=%s", absPath)
	}

	exact, trees := protectedPathsFor(goos)
	for _, p := range exact {
		if samePath(absPath, p) {
			return errors.Errorf("安全检查失败, 禁止删除系统核心路径, abs_path=%s", absPath)
		}
	}
	for _, p := range trees {
		if samePath(absPath, p) || isPathWithin(p, absPath) {
			return errors.Errorf("安全检查失败, 禁止删除系统路径子目录, abs_path=%s, unsafe_parent=%s", absPath, p)
		}
	}
	return nil
}

// protectedPathsFor 按目标操作系统返回保护路径，便于测试 darwin 列表。
func protectedPathsFor(goos string) (exact, trees []string) {
	switch goos {
	case "windows":
		systemDrive := os.Getenv("SystemDrive") + string(filepath.Separator)
		userProfile := os.Getenv("USERPROFILE")
		windowsTrees := []string{
			os.Getenv("SystemRoot"),
			os.Getenv("ProgramFiles"),
			os.Getenv("ProgramFiles(x86)"),
			os.Getenv("ProgramData"),
		}
		// 不整棵保护用户目录：%TEMP% 通常位于 %USERPROFILE%\AppData\Local\Temp，
		// 整树保护会让 SafeRemoveAll 无法清理系统临时目录。改为精确保护用户
		// 根目录，并保护桌面、文档、下载、漫游配置等敏感子目录。
		exact = append(exact, systemDrive, filepath.Join(systemDrive, "Users"), userProfile)
		if userProfile != "" {
			for _, sub := range []string{
				"Desktop", "Documents", "Downloads", "Pictures", "Videos", "Music",
				filepath.Join("AppData", "Roaming"),
				filepath.Join("AppData", "Local", "Programs"),
				filepath.Join("AppData", "Local", "Microsoft"),
			} {
				windowsTrees = append(windowsTrees, filepath.Join(userProfile, sub))
			}
		}
		return compactPaths(exact), compactPaths(windowsTrees)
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
		return errors.WithMessage(err, "路径校验失败")
	}
	filePath = CleanPath(filePath)

	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return errors.WithMessagef(err, "获取路径信息失败, filepath=%s", filePath)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.Errorf("路径不是目录，无法删除空目录, filepath=%s", filePath)
	}
	entries, err := os.ReadDir(filePath)
	if err != nil {
		return errors.WithMessagef(err, "读取目录条目失败, filepath=%s", filePath)
	}
	if len(entries) > 0 {
		return errors.Errorf("删除空目录失败（可能目录非空）, filepath=%s", filePath)
	}
	if err := os.Remove(filePath); err != nil {
		return errors.WithMessagef(err, "删除空目录失败（可能目录非空）, filepath=%s", filePath)
	}
	return nil
}
