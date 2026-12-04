//go:build unix && !linux

package fileutils

// mountPointWithin 在非 Linux 类 Unix 系统上无法可靠探测挂载点，返回 false，
// 由内置系统路径保护列表兜底。
func mountPointWithin(string) (string, bool) {
	return "", false
}
