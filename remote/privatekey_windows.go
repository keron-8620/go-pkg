//go:build windows

package remote

import (
	"fmt"
	"io"
	"os"
)

const maxPrivateKeyBytes = 1 << 20

// readPrivateKeyFile is the Windows counterpart of fileutils.ReadPrivateKeyFile.
// Windows has no portable Unix permission bits, so the strict owner/mode checks
// used on Unix are not available. Keep the checks that still prevent a path
// from being swapped after validation and cap the amount of data read.
func readPrivateKeyFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("拒绝读取符号链接私钥: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("私钥必须是普通文件: %s", path)
	}
	if info.Size() > maxPrivateKeyBytes {
		return nil, fmt.Errorf("私钥文件超过 %d 字节: %s", maxPrivateKeyBytes, path)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("私钥文件在检查后被替换: %s", path)
	}
	if opened.Size() > maxPrivateKeyBytes {
		return nil, fmt.Errorf("私钥文件超过 %d 字节: %s", maxPrivateKeyBytes, path)
	}

	data, err := io.ReadAll(io.LimitReader(file, maxPrivateKeyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPrivateKeyBytes {
		return nil, fmt.Errorf("私钥文件超过 %d 字节: %s", maxPrivateKeyBytes, path)
	}
	return data, nil
}
