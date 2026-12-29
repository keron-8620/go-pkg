package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAgentConn struct {
	closeOnce sync.Once
	closed    chan struct{}
}

func newFakeAgentConn() *fakeAgentConn {
	return &fakeAgentConn{closed: make(chan struct{})}
}

func (c *fakeAgentConn) Read([]byte) (int, error)    { return 0, io.EOF }
func (c *fakeAgentConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *fakeAgentConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func TestDialAgentWithTimeoutSuccess(t *testing.T) {
	want := newFakeAgentConn()
	conn, err := dialAgentWithTimeout(context.Background(), time.Second, func() (io.ReadWriteCloser, error) {
		return want, nil
	})
	require.NoError(t, err)
	assert.Same(t, want, conn)
	require.NoError(t, conn.Close())
}

func TestDialAgentWithTimeoutOpenError(t *testing.T) {
	openErr := errors.New("open failed")
	conn, err := dialAgentWithTimeout(context.Background(), time.Second, func() (io.ReadWriteCloser, error) {
		return nil, openErr
	})
	require.ErrorIs(t, err, openErr)
	assert.Nil(t, conn)
}

func TestDialAgentWithTimeoutAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	called := false
	conn, err := dialAgentWithTimeout(ctx, time.Second, func() (io.ReadWriteCloser, error) {
		called = true
		return newFakeAgentConn(), nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, conn)
	assert.False(t, called)
}

func TestDialAgentWithTimeoutCancelClosesLateConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	late := newFakeAgentConn()

	done := make(chan error, 1)
	go func() {
		_, err := dialAgentWithTimeout(ctx, time.Second, func() (io.ReadWriteCloser, error) {
			close(started)
			<-release
			return late, nil
		})
		done <- err
	}()

	<-started
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)

	close(release)
	select {
	case <-late.closed:
	case <-time.After(time.Second):
		t.Fatal("late agent connection was not closed")
	}
}

func TestDialAgentWithTimeoutExpiresClosesLateConnection(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	late := newFakeAgentConn()

	done := make(chan error, 1)
	go func() {
		_, err := dialAgentWithTimeout(context.Background(), 30*time.Millisecond, func() (io.ReadWriteCloser, error) {
			close(started)
			<-release
			return late, nil
		})
		done <- err
	}()

	<-started
	err := <-done
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)

	close(release)
	select {
	case <-late.closed:
	case <-time.After(time.Second):
		t.Fatal("late agent connection was not closed")
	}
}

func TestDialAgentWithTimeoutNilConnection(t *testing.T) {
	conn, err := dialAgentWithTimeout(context.Background(), time.Second, func() (io.ReadWriteCloser, error) {
		return nil, nil
	})
	require.Error(t, err)
	assert.Nil(t, conn)
}
