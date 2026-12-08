//go:build !unix && !windows

package remote

import (
	"context"
	"fmt"
	"io"
	"runtime"
)

func dialAgent(context.Context, string) (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("remote: 当前平台 %s 不支持 SSH agent", runtime.GOOS)
}
