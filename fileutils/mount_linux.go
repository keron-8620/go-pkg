//go:build linux

package fileutils

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// mountInfoPath 是 Linux 挂载表的路径；声明为变量便于测试注入读取失败。
var mountInfoPath = "/proc/self/mountinfo"

// mountPointWithin 返回 path 自身或其后代中的第一个 Linux 挂载点。
// 读取挂载表失败时返回错误：调用方（SafeRemoveAll）必须 fail-closed，
// 不能把“无法确认挂载点”当成“没有挂载点”继续递归删除。
func mountPointWithin(path string) (string, bool, error) {
	data, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return "", false, fmt.Errorf("read mount table, path=%s: %w", mountInfoPath, err)
	}
	mountPoint, found := mountPointWithinIn(string(data), path)
	return mountPoint, found, nil
}

// mountPointWithinIn 解析 mountinfo 内容，判断 path 自身或其后代是否包含
// 挂载点。先检查精确挂载点还不够：删除挂载点的祖先目录时，递归会先进入
// 挂载卷并清空其内容，最后才在挂载点本身得到 EBUSY。
func mountPointWithinIn(mountInfo, path string) (string, bool) {
	targets := mountTargets(path)
	for _, line := range strings.Split(mountInfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mountPoint := filepath.Clean(unescapeMountField(fields[4]))
		for _, target := range targets {
			if pathAtOrBelow(mountPoint, target) {
				return mountPoint, true
			}
		}
	}
	return "", false
}

// pathAtOrBelow 报告 path 是否等于 root 或位于 root 之下。
func pathAtOrBelow(path, root string) bool {
	if path == root {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(root, sep) {
		root += sep
	}
	return strings.HasPrefix(path, root)
}

// mountTargets 返回 path 的绝对形式及解析符号链接后的形式，用于与
// mountinfo 中的规范挂载点比较。
func mountTargets(path string) []string {
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		abs = filepath.Clean(path)
	}
	targets := []string{abs}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil && resolved != abs {
		targets = append(targets, resolved)
	}
	return targets
}

// unescapeMountField 还原 mountinfo 中 \040（空格）、\011（制表符）、
// \012（换行）与 \134（反斜杠）等八进制转义。
func unescapeMountField(field string) string {
	if !strings.ContainsRune(field, '\\') {
		return field
	}
	var b strings.Builder
	b.Grow(len(field))
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+3 < len(field) {
			if value, ok := parseOctalByte(field[i+1 : i+4]); ok {
				b.WriteByte(value)
				i += 3
				continue
			}
		}
		b.WriteByte(field[i])
	}
	return b.String()
}

func parseOctalByte(s string) (byte, bool) {
	value := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '7' {
			return 0, false
		}
		value = value*8 + int(s[i]-'0')
	}
	if value > 0xff {
		return 0, false
	}
	return byte(value), true
}
