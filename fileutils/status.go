//go:build unix

package fileutils

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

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
// 使用 Lstat，符号链接按链接本身报告且不递归跟随；递归深度上限与复制
// 路径一致（maxTreeDepth）。
func ListFileInfo(ctx context.Context, filePath string) (*FileInfo, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if err := ValidatePath(filePath); err != nil {
		return nil, fmt.Errorf("path validation failed: %w", err)
	}
	return listFileInfo(ctx, filePath, 0)
}

func listFileInfo(ctx context.Context, filePath string, depth int) (*FileInfo, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	if depth >= maxTreeDepth {
		return nil, fmt.Errorf("directory depth limit exceeded %d, filepath=%s", maxTreeDepth, filePath)
	}

	info, err := os.Lstat(filePath)
	if err != nil {
		return nil, fmt.Errorf("stat path, filepath=%s: %w", filePath, err)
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
		return nil, fmt.Errorf("read directory entries, dirpath=%s: %w", filePath, err)
	}
	for _, entry := range entries {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		childPath := filepath.Join(filePath, entry.Name())
		childNode, err := listFileInfo(ctx, childPath, depth+1)
		if err != nil {
			// 只附加当前条目名，完整路径由最内层错误提供；逐层拼接完整
			// 路径会让深层树的错误长度随深度平方增长。
			return nil, fmt.Errorf("process child %q: %w", entry.Name(), err)
		}
		node.Children = append(node.Children, childNode)
	}
	return node, nil
}
