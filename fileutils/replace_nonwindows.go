//go:build !windows

package fileutils

import "os"

// replaceFile 用同目录临时文件原子替换目标。Unix、plan9 与 js/wasm 上的
// os.Rename 都会替换最终组件（若最终组件是符号链接，则替换链接本身）。
func replaceFile(tempPath, dstPath string) error {
	return os.Rename(tempPath, dstPath)
}
