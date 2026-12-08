//go:build unix

package remote

import (
	"context"
	"io"
	"net"
)

func dialAgent(ctx context.Context, sock string) (io.ReadWriteCloser, error) {
	dialer := &net.Dialer{Timeout: agentDialTimeout}
	return dialer.DialContext(ctx, "unix", sock)
}
