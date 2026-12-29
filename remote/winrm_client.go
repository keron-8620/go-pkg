package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/masterzen/winrm"

	"github.com/keron-8620/go-pkg/errorx"
)

var errWinRMClientClosed = errors.New("WinRM客户端已关闭")

// WinRMClient is the client returned by NewWinRMClient. The Run* methods wrap
// masterzen/winrm's high-level command API; context cancellation and deadlines
// close connections used by the operation so an in-flight HTTP request cannot
// keep the call blocked after ctx is done.
//
// Operations are serialized. Callers may run at most one command at a time on
// a client; the transport itself also pins a single connection for NTLM and
// CredSSP. Call Close when the client is no longer needed to release pooled
// connections; the client must not be reused after Close.
type WinRMClient struct {
	client *winrm.Client
	sem    chan struct{}

	mu     sync.Mutex
	active *winRMOperation
	conns  map[*winRMConn]struct{}
	closed bool
}

type winRMOperation struct {
	ctx         context.Context
	stop        chan struct{}
	watcherDone chan struct{}
	aborted     bool
	cause       error
}

type winRMConn struct {
	net.Conn
	client *WinRMClient
}

func (c *winRMConn) Close() error {
	c.client.untrack(c)
	return c.Conn.Close()
}

func (c *WinRMClient) untrack(conn *winRMConn) {
	c.mu.Lock()
	delete(c.conns, conn)
	c.mu.Unlock()
}

func (c *WinRMClient) closedError() error {
	return Registry.Wrapf(errWinRMClientClosed, errorx.CodeConfigError, "WinRM客户端已关闭")
}

// dial is injected into every upstream transport. It uses the context of the
// wrapper operation that is currently running (if any) so a blocked dial is
// interrupted by cancellation too.
func (c *WinRMClient) dial(network, addr string) (net.Conn, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedError()
	}
	op := c.active
	c.mu.Unlock()

	ctx := context.Background()
	if op != nil {
		ctx = op.ctx
	}
	dialer := net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	raw, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	conn := &winRMConn{Conn: raw, client: c}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = raw.Close()
		return nil, c.closedError()
	}
	if op != nil && (c.active != op || op.aborted || op.ctx.Err() != nil) {
		cause := op.ctx.Err()
		c.mu.Unlock()
		_ = raw.Close()
		if cause == nil {
			cause = context.Canceled
		}
		return nil, cause
	}
	c.conns[conn] = struct{}{}
	c.mu.Unlock()
	return conn, nil
}

func (c *WinRMClient) watch(op *winRMOperation) {
	defer close(op.watcherDone)

	select {
	case <-op.stop:
		return
	case <-op.ctx.Done():
	}

	c.mu.Lock()
	if c.active != op {
		c.mu.Unlock()
		return
	}
	op.aborted = true
	op.cause = op.ctx.Err()
	conns := make([]*winRMConn, 0, len(c.conns))
	for conn := range c.conns {
		conns = append(conns, conn)
	}
	c.conns = make(map[*winRMConn]struct{})
	c.mu.Unlock()

	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (c *WinRMClient) begin(ctx context.Context) (*winRMOperation, error) {
	if ctx == nil {
		return nil, Registry.New(errorx.CodeInvalidParam, "WinRM context 不能为空")
	}
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		<-c.sem
		return nil, err
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		<-c.sem
		return nil, c.closedError()
	}
	op := &winRMOperation{
		ctx:         ctx,
		stop:        make(chan struct{}),
		watcherDone: make(chan struct{}),
	}
	c.active = op
	c.mu.Unlock()

	go c.watch(op)
	return op, nil
}

// finish detaches op and waits for the watcher, so cancellation cleanup of the
// operation's connections is complete before the next serialized operation can
// start.
func (c *WinRMClient) finish(op *winRMOperation) error {
	c.mu.Lock()
	if c.active == op {
		c.active = nil
	}
	aborted := op.aborted
	cause := op.cause
	c.mu.Unlock()

	close(op.stop)
	<-op.watcherDone
	<-c.sem

	if aborted {
		return cause
	}
	return nil
}

// Close releases pooled connections. It is safe to call multiple times.
func (c *WinRMClient) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	conns := make([]*winRMConn, 0, len(c.conns))
	for conn := range c.conns {
		conns = append(conns, conn)
	}
	c.conns = make(map[*winRMConn]struct{})
	c.mu.Unlock()

	var errs []error
	for _, conn := range conns {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Run runs a command on the remote host. It is the non-context convenience
// wrapper around RunWithContext.
func (c *WinRMClient) Run(command string, stdout, stderr io.Writer) (int, error) {
	return c.RunWithContext(context.Background(), command, stdout, stderr)
}

// RunWithContext runs a command and aborts the in-flight HTTP request when ctx
// is canceled or its deadline expires. On cancellation it returns exit code 1
// and the context error.
func (c *WinRMClient) RunWithContext(ctx context.Context, command string, stdout, stderr io.Writer) (int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return 1, err
	}
	exitCode, runErr := c.client.RunWithContext(ctx, command, stdout, stderr)
	if cancelErr := c.finish(op); cancelErr != nil {
		return 1, cancelErr
	}
	return exitCode, runErr
}

// RunWithString is the deprecated non-context form of
// RunWithContextWithString.
func (c *WinRMClient) RunWithString(command string, stdin string) (string, string, int, error) {
	return c.RunWithContextWithString(context.Background(), command, stdin)
}

// RunWithContextWithString runs a command, returning stdout, stderr and exit
// code. Cancellation aborts the in-flight HTTP request.
func (c *WinRMClient) RunWithContextWithString(ctx context.Context, command string, stdin string) (string, string, int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return "", "", 1, err
	}
	stdout, stderr, exitCode, runErr := c.client.RunWithContextWithString(ctx, command, stdin)
	if cancelErr := c.finish(op); cancelErr != nil {
		return "", "", 1, cancelErr
	}
	return stdout, stderr, exitCode, runErr
}

// RunCmdWithContext runs a command and returns stdout, stderr and exit code.
func (c *WinRMClient) RunCmdWithContext(ctx context.Context, command string) (string, string, int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return "", "", 1, err
	}
	stdout, stderr, exitCode, runErr := c.client.RunCmdWithContext(ctx, command)
	if cancelErr := c.finish(op); cancelErr != nil {
		return "", "", 1, cancelErr
	}
	return stdout, stderr, exitCode, runErr
}

// RunPSWithString is the deprecated non-context form of
// RunPSWithContextWithString.
func (c *WinRMClient) RunPSWithString(command string, stdin string) (string, string, int, error) {
	return c.RunPSWithContextWithString(context.Background(), command, stdin)
}

// RunPSWithContextWithString runs an encoded PowerShell command with stdin.
func (c *WinRMClient) RunPSWithContextWithString(ctx context.Context, command string, stdin string) (string, string, int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return "", "", 1, err
	}
	stdout, stderr, exitCode, runErr := c.client.RunPSWithContextWithString(ctx, command, stdin)
	if cancelErr := c.finish(op); cancelErr != nil {
		return "", "", 1, cancelErr
	}
	return stdout, stderr, exitCode, runErr
}

// RunPSWithContext runs an encoded PowerShell command.
func (c *WinRMClient) RunPSWithContext(ctx context.Context, command string) (string, string, int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return "", "", 1, err
	}
	stdout, stderr, exitCode, runErr := c.client.RunPSWithContext(ctx, command)
	if cancelErr := c.finish(op); cancelErr != nil {
		return "", "", 1, cancelErr
	}
	return stdout, stderr, exitCode, runErr
}

// RunWithInput is the deprecated non-context form of
// RunWithContextWithInput.
func (c *WinRMClient) RunWithInput(command string, stdout, stderr io.Writer, stdin io.Reader) (int, error) {
	return c.RunWithContextWithInput(context.Background(), command, stdout, stderr, stdin)
}

// RunWithContextWithInput runs a command with stdin and aborts the in-flight
// HTTP request when ctx is canceled or its deadline expires.
func (c *WinRMClient) RunWithContextWithInput(ctx context.Context, command string, stdout, stderr io.Writer, stdin io.Reader) (int, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return 1, err
	}
	exitCode, runErr := c.client.RunWithContextWithInput(ctx, command, stdout, stderr, stdin)
	if cancelErr := c.finish(op); cancelErr != nil {
		return 1, cancelErr
	}
	return exitCode, runErr
}
