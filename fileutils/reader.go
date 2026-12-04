//go:build unix

package fileutils

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// errFileExists 构造“目标已存在”错误，同时满足：
//   - errors.Is(err, os.ErrExist) == true
//   - errors.Is(err, ErrPathExist) == true
//   - 错误消息包含具体路径，便于排查
func errFileExists(filePath string) error {
	return &fileExistsError{path: filePath}
}

// fileExistsError 是同时匹配 os.ErrExist 与 ErrPathExist 的单行错误。
// 使用自定义 Unwrap() []error 而不是 errors.Join，避免消息中混入换行，
// 便于日志与命令行输出。
type fileExistsError struct {
	path string
}

func (e *fileExistsError) Error() string {
	return fmt.Sprintf("file already exists: %s", e.path)
}

func (e *fileExistsError) Unwrap() []error {
	return []error{os.ErrExist, ErrPathExist}
}

// WriteReaderToFile 将 reader 中的内容原子写入 filePath。
//
// fileMode 为 0 时使用默认权限 0644；覆盖已存在的普通文件时取原权限位与
// fileMode 权限位的交集：只可能收紧或保持不变，不会放宽，也允许调用方主动
// 收紧。新建文件使用 fileMode。父目录以 0755 创建（与 EnsureParentDir 一致，
// 实际权限受进程 umask 影响）。overwrite=false 时通过硬链接实现
// “不存在才创建”的原子语义，不会覆盖并发写入的同名文件。目标已存在且是
// 普通文件时，返回的错误同时满足 errors.Is(err, os.ErrExist) 与
// errors.Is(err, ErrPathExist)；目标为目录时无论 overwrite 取值都返回
// ErrPathExist，避免把“类型错误”误报成“文件已存在”。在不支持硬链接的
// 文件系统（FAT/exFAT、部分网络文件系统等）上退化为 O_EXCL 复制，仍不会
// 覆盖已有文件，但崩溃时可能留下部分目标文件。
// 失败时会清理临时文件。
func WriteReaderToFile(
	ctx context.Context,
	fileReader io.Reader,
	filePath string,
	fileMode os.FileMode,
	overwrite bool,
) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if fileReader == nil {
		return errors.New("fileReader cannot be nil")
	}
	if strings.TrimSpace(filePath) == "" {
		return errors.New("filePath cannot be empty")
	}
	if err := ValidatePath(filePath); err != nil {
		return fmt.Errorf("path validation failed: %w", err)
	}
	filePath = cleanPath(filePath)
	requestedMode := fileMode
	if fileMode == 0 {
		fileMode = 0o644
	}
	targetMode := fileMode

	info, statErr := os.Lstat(filePath)
	switch {
	case statErr == nil:
		if info.IsDir() {
			return fmt.Errorf("%w: destination path is a directory, cannot overwrite file: %s", ErrPathExist, filePath)
		}
		if !overwrite {
			return errFileExists(filePath)
		}
		// 覆盖已有普通文件时取原权限与请求权限的交集：不因默认值放宽，同时
		// 允许显式传入更严格的 mode 主动收紧。符号链接不算普通文件，替换
		// 链接后按新建文件处理，避免继承链接自身的 0777 权限。
		if info.Mode().IsRegular() {
			if requestedMode == 0 {
				targetMode = info.Mode().Perm()
			} else {
				targetMode = info.Mode().Perm() & requestedMode.Perm()
			}
		}
	case !errors.Is(statErr, os.ErrNotExist):
		return fmt.Errorf("inspect file status: %s: %w", filePath, statErr)
	}

	dir := filepath.Dir(filePath)
	if err := EnsureParentDir(filePath); err != nil {
		return fmt.Errorf("create directory: %s: %w", dir, err)
	}

	// 与 serializer 的原子写入（serializer/utils.go writeFileAtomic）模式一致：
	// 临时文件 -> Chmod -> Sync -> Rename。两者是独立模块，无法共享实现；
	// 改动其中一处时请同步检查另一处。
	tempFile, err := os.CreateTemp(dir, "."+filepath.Base(filePath)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %s: %w", dir, err)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()

	if _, err := io.Copy(tempFile, ctxReader{ctx: ctx, r: fileReader}); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("copy data to temporary file: %s: %w", tempPath, err)
	}
	if err := tempFile.Chmod(targetMode); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("set temporary file permissions: %s: %w", tempPath, err)
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return fmt.Errorf("fsync temporary file: %s: %w", tempPath, err)
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("close temporary file: %s: %w", tempPath, err)
	}

	if overwrite {
		if err := replaceFile(tempPath, filePath); err != nil {
			return err
		}
		return syncDir(dir)
	}

	if err := createExclusiveFromTemp(ctx, tempPath, filePath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errFileExists(filePath)
		}
		return fmt.Errorf("create destination file: %s: %w", filePath, err)
	}
	return nil
}
