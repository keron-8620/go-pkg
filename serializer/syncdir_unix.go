//go:build !windows

package serializer

import "os"

// syncDir 尽力同步目录项；调用方忽略返回的错误。
func syncDir(dir string) error {
	// #nosec G304 -- dir is the parent directory of a file just written by the
	// caller; it is intentionally path-based and only used for fsync.
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	return file.Sync()
}
