//go:build unix

package fileutils

import "os"

// replaceFile 用同目录临时文件原子替换目标。Unix 上的 os.Rename 会替换
// 最终组件（若最终组件是符号链接，则替换链接本身，不跟随链接目标）。
func replaceFile(tempPath, dstPath string) error {
	return os.Rename(tempPath, dstPath)
}
