//go:build windows

package fileutils

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	moveFileReplaceExisting = 0x1
	moveFileWriteThrough    = 0x8
)

var moveFileExW = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

// replaceFile 用 MoveFileEx(MOVEFILE_REPLACE_EXISTING) 原子替换目标。
// 旧实现“先 Remove 再 Rename”在第二次 rename 失败时会丢失旧目标；
// MoveFileExW 由内核完成替换，不再存在这个窗口。
func replaceFile(tempPath, dstPath string) error {
	from, err := syscall.UTF16PtrFromString(tempPath)
	if err != nil {
		return &os.LinkError{Op: "MoveFileEx", Old: tempPath, New: dstPath, Err: err}
	}
	to, err := syscall.UTF16PtrFromString(dstPath)
	if err != nil {
		return &os.LinkError{Op: "MoveFileEx", Old: tempPath, New: dstPath, Err: err}
	}
	r1, _, callErr := moveFileExW.Call(
		uintptr(unsafe.Pointer(from)),
		uintptr(unsafe.Pointer(to)),
		uintptr(moveFileReplaceExisting|moveFileWriteThrough),
	)
	if r1 != 0 {
		return nil
	}
	if callErr == nil || callErr == syscall.Errno(0) {
		callErr = syscall.EINVAL
	}
	return &os.LinkError{Op: "MoveFileEx", Old: tempPath, New: dstPath, Err: callErr}
}
