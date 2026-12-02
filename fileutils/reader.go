package fileutils

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"emperror.dev/errors"
)

// WriteReaderToFile 将 reader 中的内容原子写入 filePath。
//
// fileMode 为 0 时使用默认权限 0644；overwrite=false 时通过硬链接实现
// “不存在才创建”的原子语义，不会覆盖并发写入的同名文件。在不支持硬链接
// 的平台/文件系统（plan9、FAT/exFAT 等）上退化为 O_EXCL 复制，仍不会覆盖
// 已有文件，但崩溃时可能留下部分目标文件。失败时会清理临时文件。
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
		return errors.New("fileReader 不能为空")
	}
	if strings.TrimSpace(filePath) == "" {
		return errors.New("filePath 不能为空")
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return errors.WithMessage(err, "路径校验失败")
	}
	filePath = CleanPath(filePath)
	if fileMode == 0 {
		fileMode = 0o644
	}

	if !overwrite {
		if _, err := os.Lstat(filePath); err == nil {
			return errors.NewWithDetails("文件已存在: %s", filePath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.WithMessagef(err, "检查文件状态失败: %s", filePath)
		}
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return errors.WithMessagef(err, "创建目录失败: %s", dir)
	}

	tempFile, err := os.CreateTemp(dir, "."+filepath.Base(filePath)+".tmp-*")
	if err != nil {
		return errors.WithMessagef(err, "创建临时文件失败: %s", dir)
	}
	tempPath := tempFile.Name()
	defer func() { _ = os.Remove(tempPath) }()

	if _, err := io.Copy(tempFile, ctxReader{ctx: ctx, r: fileReader}); err != nil {
		_ = tempFile.Close()
		return errors.WithMessagef(err, "复制数据到临时文件失败: %s", tempPath)
	}
	if err := tempFile.Chmod(fileMode); err != nil {
		_ = tempFile.Close()
		return errors.WithMessagef(err, "设置临时文件权限失败: %s", tempPath)
	}
	if err := tempFile.Sync(); err != nil {
		_ = tempFile.Close()
		return errors.WithMessagef(err, "同步临时文件失败: %s", tempPath)
	}
	if err := tempFile.Close(); err != nil {
		return errors.WithMessagef(err, "关闭临时文件失败: %s", tempPath)
	}

	if overwrite {
		if err := replaceFile(tempPath, filePath); err != nil {
			return err
		}
		return syncDir(dir)
	}

	if err := createExclusiveFromTemp(ctx, tempPath, filePath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.NewWithDetails("文件已存在: %s", filePath)
		}
		return errors.WithMessagef(err, "创建目标文件失败: %s", filePath)
	}
	return nil
}
