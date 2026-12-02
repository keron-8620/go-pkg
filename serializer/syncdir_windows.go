//go:build windows

package serializer

// syncDir 在 Windows 上为 no-op：目录句柄不支持 fsync 语义。
func syncDir(string) error {
	return nil
}
