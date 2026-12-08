//go:build windows

package remote

import (
	"context"
	"fmt"
	"io"
	"os"
)

// OpenSSH for Windows exposes its agent as a named pipe, normally
// \\.\pipe\openssh-ssh-agent, rather than a Unix domain socket.
func dialAgent(ctx context.Context, sock string) (io.ReadWriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(sock, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("连接 SSH agent 命名管道失败: %w", err)
	}
	if err := ctx.Err(); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
