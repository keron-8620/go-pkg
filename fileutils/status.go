package fileutils

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"emperror.dev/errors"
)

const maxListDepth = 64

// FileInfo 文件/目录的结构化信息（JSON 友好）。
type FileInfo struct {
	Name      string      `json:"name"`
	Size      int64       `json:"size"`
	ModTime   string      `json:"mod_time"` // 标准化时间格式（RFC3339）
	Mode      string      `json:"mode"`
	IsDir     bool        `json:"is_dir"`
	IsSymlink bool        `json:"is_symlink,omitempty"`
	Children  []*FileInfo `json:"children,omitempty"`
}

// ListFileInfo 递归获取路径的文件/目录信息。
// 使用 Lstat，符号链接按链接本身报告且不递归跟随；递归深度上限为 64。
func ListFileInfo(ctx context.Context, filePath string) (*FileInfo, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if err := ValidatePath(ctx, filePath); err != nil {
		return nil, errors.WithMessage(err, "路径校验失败")
	}
	return listFileInfo(ctx, filePath, 0)
}

func listFileInfo(ctx context.Context, filePath string, depth int) (*FileInfo, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if depth >= maxListDepth {
		return nil, errors.Errorf("目录层级超过上限 %d, filepath=%s", maxListDepth, filePath)
	}

	info, err := os.Lstat(filePath)
	if err != nil {
		return nil, errors.WithMessagef(err, "获取路径基础信息失败, filepath=%s", filePath)
	}
	node := &FileInfo{
		Name:      info.Name(),
		Size:      info.Size(),
		ModTime:   info.ModTime().Format(time.RFC3339),
		Mode:      info.Mode().String(),
		IsDir:     info.IsDir(),
		IsSymlink: info.Mode()&os.ModeSymlink != 0,
	}
	if !node.IsDir || node.IsSymlink {
		return node, nil
	}

	entries, err := os.ReadDir(filePath)
	if err != nil {
		return nil, errors.WithMessagef(err, "读取目录条目失败, dirpath=%s", filePath)
	}
	for _, entry := range entries {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		childPath := filepath.Join(filePath, entry.Name())
		childNode, err := listFileInfo(ctx, childPath, depth+1)
		if err != nil {
			return nil, errors.WithMessagef(err, "处理子项失败, child_path=%s", childPath)
		}
		node.Children = append(node.Children, childNode)
	}
	return node, nil
}
