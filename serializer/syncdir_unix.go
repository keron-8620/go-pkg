//go:build !windows

package serializer

import "os"

// syncDir 尽力同步目录项；调用方忽略返回的错误。
func syncDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	return file.Sync()
}
