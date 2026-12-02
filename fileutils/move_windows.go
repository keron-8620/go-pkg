//go:build windows

package fileutils

import (
	"errors"
	"syscall"
)

func isCrossDevice(err error) bool {
	// Windows 的跨卷错误是 ERROR_NOT_SAME_DEVICE(17)，不是 Unix 的 EXDEV；
	// 两者都识别，避免 Windows 上“目标不存在”的跨卷 Move 直接失败。
	return errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.Errno(17))
}
