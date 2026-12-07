//go:build unix && !linux

package fileutils

// mountPointWithin 在非 Linux 类 Unix 系统上无法可靠探测挂载点，返回
// false 且不报错（这些平台没有可选的挂载表实现，保持原有行为），由内置
// 系统路径保护列表兜底。
func mountPointWithin(string) (string, bool, error) {
	return "", false, nil
}
