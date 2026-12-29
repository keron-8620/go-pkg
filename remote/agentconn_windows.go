//go:build windows

package remote

import (
	"context"
	"fmt"
	"io"
	"os"
)

// fileFlagOverlapped is FILE_FLAG_OVERLAPPED (0x40000000). The Go os package
// reserves the high bits of its open flags for Windows CreateFile flags; when
// this bit is set, os.File uses the IOCP poller instead of synchronous I/O.
const fileFlagOverlapped = 0x40000000

// OpenSSH for Windows exposes its agent as a named pipe, normally
// \\.\pipe\openssh-ssh-agent, rather than a Unix domain socket. The pipe must
// be opened for overlapped I/O: ssh/agent reads and writes concurrently on the
// same connection, and synchronous I/O on a Windows pipe handle serializes
// them, deadlocking the agent request before it is sent.
//
// os.OpenFile cannot be canceled, so dialAgentWithTimeout bounds the caller's
// wait by ctx and agentDialTimeout and closes a connection that arrives late.
func dialAgent(ctx context.Context, sock string) (io.ReadWriteCloser, error) {
	return dialAgentWithTimeout(ctx, agentDialTimeout, func() (io.ReadWriteCloser, error) {
		file, err := os.OpenFile(sock, os.O_RDWR|fileFlagOverlapped, 0)
		if err != nil {
			return nil, fmt.Errorf("连接 SSH agent 命名管道失败: %w", err)
		}
		return file, nil
	})
}
