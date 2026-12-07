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
	"syscall"
)

// Remove 删除文件或空目录。路径不存在 → 返回 nil；目录非空 → 返回错误。
// 使用 Lstat，因此悬空符号链接也会被删除。
func Remove(filePath string) error {
	if err := ValidatePath(filePath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}
	filePath = cleanPath(filePath)

	if _, err := os.Lstat(filePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect path status, filepath=%s: %w", filePath, err)
	}
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("remove file or empty directory, filepath=%s: %w", filePath, err)
	}
	return nil
}

// RemoveAll 删除路径及其所有子项（递归删除）。路径不存在 → 返回 nil。
// 删除过程中会响应上下文取消；符号链接只删除链接本身，不跟随目标。
func RemoveAll(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(filePath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}
	cleaned := cleanPath(filePath)
	abs, err := filepath.Abs(cleaned)
	if err != nil {
		return fmt.Errorf("resolve absolute path, filepath=%s: %w", cleaned, err)
	}
	if filepath.Dir(abs) == abs {
		return fmt.Errorf("safety check failed, refusing to recursively remove the root directory, abs_path=%s", abs)
	}
	if cwd, cwdErr := os.Getwd(); cwdErr == nil && samePath(abs, cwd) {
		return fmt.Errorf("safety check failed, refusing to recursively remove the current working directory, abs_path=%s", abs)
	}
	if err := removeAll(ctx, cleaned); err != nil {
		return fmt.Errorf("recursively remove path, filepath=%s: %w", cleaned, err)
	}
	return nil
}

func removeAll(ctx context.Context, filePath string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context error: %w", err)
	}
	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect path status, filepath=%s: %w", filePath, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(filePath); err != nil {
			return fmt.Errorf("remove path, filepath=%s: %w", filePath, err)
		}
		return nil
	}

	entries, err := os.ReadDir(filePath)
	if err != nil {
		return fmt.Errorf("read directory entries, dirpath=%s: %w", filePath, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context error: %w", err)
		}
		if err := removeAll(ctx, filepath.Join(filePath, entry.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(filePath); err != nil {
		return fmt.Errorf("remove directory, dirpath=%s: %w", filePath, err)
	}
	return nil
}

// SafeRemoveAll 安全删除路径（防止误删系统/关键目录）。
//
// 检查项:
//  1. 拒绝卷根目录和系统核心路径及其子树；Linux 上通过 /proc/self/mountinfo
//     识别挂载点，其他 Unix 平台只能识别内置保护列表。Linux 上读取挂载表
//     失败时按 fail-closed 处理，返回包装 ErrProtectedPath 的错误而不是继续
//     删除；
//  2. 拒绝删除当前工作目录或其父目录；
//  3. 解析父目录中的符号链接后再做判断，避免通过 symlink 绕过保护；
//  4. 路径本身是符号链接时只删除链接，不删除链接目标。
func SafeRemoveAll(ctx context.Context, filePath string) error {
	return SafeRemoveAllWithOptions(ctx, filePath, SafeRemoveOptions{})
}

// SafeRemoveOptions 控制 SafeRemoveAllWithOptions 的额外保护策略。
type SafeRemoveOptions struct {
	// AdditionalProtected 是调用方需要额外保护的路径；删除目标等于这些
	// 路径或位于其内部时会被拒绝。相对路径按当前工作目录解析。
	AdditionalProtected []string

	// AllowSystemSubdirs 为 true 时，允许删除受保护系统目录的子项
	// （例如 /home/user/tmp），但仍拒绝删除受保护目录本身。默认 false，
	// 与 SafeRemoveAll 的保守行为一致。
	AllowSystemSubdirs bool
}

// SafeRemoveAllWithOptions 与 SafeRemoveAll 相同，但允许追加保护路径或放宽
// 系统目录子树的限制。安全语义仍是 best-effort。
func SafeRemoveAllWithOptions(ctx context.Context, filePath string, opts SafeRemoveOptions) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := ValidatePath(filePath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}

	absPath, err := filepath.Abs(cleanPath(filePath))
	if err != nil {
		return fmt.Errorf("resolve absolute path, filepath=%s: %w", filePath, err)
	}

	// 解析父目录中的符号链接；最终组件本身如果是链接，只删链接，因此不解析它。
	// 后续检查与实际删除都使用解析后的路径，避免“检查的是 A、删的是 B”。
	checkPath := absPath
	if resolvedParent, evalErr := filepath.EvalSymlinks(filepath.Dir(absPath)); evalErr == nil {
		checkPath = filepath.Join(resolvedParent, filepath.Base(absPath))
	}
	if err := rejectUnsafeRemovePathForOpts(checkPath, runtime.GOOS, opts); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get current working directory: %w", err)
	}
	if resolvedCwd, evalErr := filepath.EvalSymlinks(cwd); evalErr == nil {
		cwd = resolvedCwd
	}
	if samePath(checkPath, cwd) {
		return fmt.Errorf("safety check failed, refusing to remove the current working directory, abs_path=%s, cwd=%s: %w", checkPath, cwd, ErrProtectedPath)
	}
	if isPathWithin(checkPath, cwd) {
		return fmt.Errorf("safety check failed, refusing to remove a parent of the current working directory, abs_path=%s, cwd=%s: %w", checkPath, cwd, ErrProtectedPath)
	}

	info, lstatErr := os.Lstat(checkPath)
	if lstatErr != nil {
		if errors.Is(lstatErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("inspect path status, filepath=%s: %w", checkPath, lstatErr)
	}
	// 路径本身是符号链接时只删除链接，不应因链接目标恰好是挂载点而拒绝。
	// 同时检查 path 自身及其后代：若删除目标包含挂载点，递归会先进入挂载
	// 卷并清空其内容，最后才在挂载点本身得到 EBUSY，造成不可逆的数据丢失。
	// 挂载表不可读时必须 fail-closed：继续删除等于在无法确认挂载点的情况下
	// 递归清空可能挂着其他文件系统的目录。
	if info.Mode()&os.ModeSymlink == 0 {
		mountPoint, isMount, mountErr := mountPointWithin(checkPath)
		if mountErr != nil {
			return newJoinedError(
				fmt.Sprintf("safety check failed, refusing to remove because the mount table cannot be read, abs_path=%s: %v", checkPath, mountErr),
				mountErr,
				ErrProtectedPath,
			)
		}
		if isMount {
			return fmt.Errorf("safety check failed, refusing to remove a directory containing a mount point, abs_path=%s, mount_point=%s: %w", checkPath, mountPoint, ErrProtectedPath)
		}
	}

	return RemoveAll(ctx, checkPath)
}

// 注意：SafeRemoveAll 是“防止误删”的最佳努力（best-effort），不是抵御
// 并发符号链接替换的安全边界。检查与删除之间仍存在 TOCTOU 窗口。
func rejectUnsafeRemovePathFor(absPath, goos string) error {
	return rejectUnsafeRemovePathForOpts(absPath, goos, SafeRemoveOptions{})
}

// resolveProtectedPath 尽量把调用方给出的保护路径解析为真实路径，规则与
// SafeRemoveAllWithOptions 一致：解析父目录中的符号链接，不跟随最终组件。
func resolveProtectedPath(p string) string {
	abs, err := filepath.Abs(cleanPath(p))
	if err != nil {
		return p
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	if resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(resolvedParent, filepath.Base(abs))
	}
	return abs
}

func rejectUnsafeRemovePathForOpts(absPath, goos string, opts SafeRemoveOptions) error {
	if filepath.Dir(absPath) == absPath {
		return fmt.Errorf("safety check failed, refusing to remove a protected system path, abs_path=%s: %w", absPath, ErrProtectedPath)
	}

	exact, trees := protectedPathsFor(goos)
	compare := func(p string) string { return normalizeForCompareFor(p, goos) }
	checked := compare(absPath)
	for _, p := range opts.AdditionalProtected {
		// 解析符号链接后再比较：保护 /tmp/alias 时，实际删除路径可能已经
		// 被解析为 /tmp/real，字面比较会漏判。
		cmp := compare(resolveProtectedPath(p))
		// 保护路径本身、其子路径，以及它的祖先目录：删除祖先会连带删除
		// 受保护路径。挂载点保护（sync.go）已是双向语义，这里保持一致。
		if samePath(checked, cmp) || isPathWithin(cmp, checked) || isPathWithin(checked, cmp) {
			return fmt.Errorf("safety check failed, refusing to remove a protected path, abs_path=%s, protected=%s: %w", absPath, p, ErrProtectedPath)
		}
	}
	for _, p := range exact {
		if samePath(checked, compare(p)) {
			return fmt.Errorf("safety check failed, refusing to remove a protected system path, abs_path=%s: %w", absPath, ErrProtectedPath)
		}
	}
	for _, p := range trees {
		cmp := compare(p)
		if samePath(checked, cmp) {
			return fmt.Errorf("safety check failed, refusing to remove a protected system path, abs_path=%s: %w", absPath, ErrProtectedPath)
		}
		if !opts.AllowSystemSubdirs && isPathWithin(cmp, checked) {
			return fmt.Errorf("safety check failed, refusing to remove a subdirectory of a protected system path, abs_path=%s, unsafe_parent=%s (set AllowSystemSubdirs to permit): %w", absPath, p, ErrProtectedPath)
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
		return compactPaths(exact, goos), compactPaths(darwinTrees, goos)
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
		return compactPaths(unixExact, goos), compactPaths(unixTrees, goos)
	}
}

func compactPaths(paths []string, goos string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		cleaned := normalizeForCompareFor(p, goos)
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, p)
	}
	return out
}

// RemoveEmptyDir 仅删除空目录。路径不存在 → 返回 nil；非目录或非空 → 返回错误。
func RemoveEmptyDir(filePath string) error {
	if err := ValidatePath(filePath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}
	filePath = cleanPath(filePath)

	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat path, filepath=%s: %w", filePath, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path is not a directory, cannot remove empty directory, filepath=%s: %w", filePath, ErrIsDirectory)
	}
	entries, err := os.ReadDir(filePath)
	if err != nil {
		return fmt.Errorf("read directory entries, filepath=%s: %w", filePath, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("remove empty directory failed, filepath=%s: %w", filePath, ErrDirectoryNotEmpty)
	}
	if err := os.Remove(filePath); err != nil {
		if errors.Is(err, syscall.ENOTEMPTY) {
			return newJoinedError(fmt.Sprintf("remove empty directory failed, filepath=%s", filePath), ErrDirectoryNotEmpty, err)
		}
		return fmt.Errorf("remove empty directory failed, filepath=%s: %w", filePath, err)
	}
	return nil
}
