//go:build unix && !linux

package fileutils

import (
	"context"
	"os"
)

// copyFileSparse 在非 Linux 平台不可用，返回 false 让调用方走普通复制。
func copyFileSparse(ctx context.Context, dst, src *os.File) (bool, error) {
	return false, nil
}

// copyFileXattrs 在非 Linux 平台暂未实现，静默跳过。
func copyFileXattrs(src, dst string) error {
	return nil
}
