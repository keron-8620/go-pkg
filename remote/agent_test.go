//go:build unix

package remote

import (
	"context"
	"net"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh/agent"
)

func startTestAgent(t *testing.T) string {
	t.Helper()

	socketPath := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socketPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	keyring := agent.NewKeyring()
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = agent.ServeAgent(keyring, conn)
			}()
		}
	}()

	return socketPath
}

func TestDialAgent(t *testing.T) {
	socketPath := startTestAgent(t)

	conn, err := dialAgent(context.Background(), socketPath)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	keys, err := agent.NewClient(conn).List()
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestResolveSSHAuth_Agent(t *testing.T) {
	socketPath := startTestAgent(t)
	t.Setenv("SSH_AUTH_SOCK", socketPath)

	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		EnableAgent: true,
	})
	require.NoError(t, err)
	assert.Len(t, methods, 1)
	require.NotNil(t, cleanup)
	cleanup()
}

func TestResolveSSHAuth_OnAgentError(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "missing.sock")
	t.Setenv("SSH_AUTH_SOCK", socketPath)

	var failedPath string
	var failedErr error
	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		Password:    "secret",
		EnableAgent: true,
		OnAgentError: func(path string, err error) {
			failedPath = path
			failedErr = err
		},
	})
	require.NoError(t, err)
	assert.Len(t, methods, 2)
	assert.Equal(t, socketPath, failedPath)
	assert.Error(t, failedErr)
	cleanup()
}
