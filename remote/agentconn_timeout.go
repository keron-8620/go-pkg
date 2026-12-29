package remote

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"
)

type agentOpenResult struct {
	conn io.ReadWriteCloser
	err  error
}

// dialAgentWithTimeout runs a potentially blocking agent open in a goroutine
// so the caller's wait is bounded by ctx and timeout. The platforms that need
// this helper have no cancelable open call; if the open completes after the
// wait, the connection is closed instead of being leaked.
func dialAgentWithTimeout(
	ctx context.Context,
	timeout time.Duration,
	open func() (io.ReadWriteCloser, error),
) (io.ReadWriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = agentDialTimeout
	}

	done := make(chan struct{})
	results := make(chan agentOpenResult)
	go func() {
		conn, err := open()
		select {
		case results <- agentOpenResult{conn: conn, err: err}:
		case <-done:
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		close(done)
		return nil, ctx.Err()
	case <-timer.C:
		close(done)
		return nil, fmt.Errorf("连接 SSH agent 超时（%s）: %w", timeout, os.ErrDeadlineExceeded)
	case res := <-results:
		if err := ctx.Err(); err != nil {
			if res.conn != nil {
				_ = res.conn.Close()
			}
			return nil, err
		}
		if res.err != nil {
			return nil, res.err
		}
		if res.conn == nil {
			return nil, fmt.Errorf("SSH agent 打开返回空连接")
		}
		return res.conn, nil
	}
}
