//go:build !unix && !windows

package fileutils

func isCrossDevice(error) bool {
	return false
}
