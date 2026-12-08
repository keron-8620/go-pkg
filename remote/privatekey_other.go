//go:build !unix && !windows

package remote

import (
	"fmt"
	"runtime"
)

func readPrivateKeyFile(string) ([]byte, error) {
	return nil, fmt.Errorf("remote: 当前平台 %s 不支持读取 SSH 私钥", runtime.GOOS)
}
