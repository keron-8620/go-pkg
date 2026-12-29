package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/keron-8620/go-pkg/errorx"
)

func writePrivateKey(t *testing.T, path, passphrase string) {
	t.Helper()

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(privateKey, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(privateKey, "", []byte(passphrase))
	}
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(block), 0o600))
}

func TestDialSSH_Validation(t *testing.T) {
	ctx := context.Background()
	authMethods := []ssh.AuthMethod{ssh.Password("secret")}

	tests := []struct {
		name string
		cfg  SSHConfig
	}{
		{name: "missing address", cfg: SSHConfig{User: "root", AuthMethods: authMethods}},
		{name: "missing user", cfg: SSHConfig{Addr: "127.0.0.1:22", AuthMethods: authMethods}},
		{name: "missing auth", cfg: SSHConfig{Addr: "127.0.0.1:22", User: "root"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := DialSSH(ctx, tt.cfg)
			require.Error(t, err)
			assert.Nil(t, client)
			assert.True(t, errorx.IsCode(err, errorx.CodeMissingParam))
		})
	}
}

func TestDialSSH_InvalidAddress(t *testing.T) {
	_, err := DialSSH(context.Background(), SSHConfig{
		Addr:        "127.0.0.1:not-a-port",
		User:        "root",
		AuthMethods: []ssh.AuthMethod{ssh.Password("secret")},
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeInvalidFormat))
}

func TestNormalizeSSHAddr(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr errorx.BizCode
	}{
		{name: "host and port", in: "127.0.0.1:2222", want: "127.0.0.1:2222"},
		{name: "default port", in: "example.com", want: "example.com:22"},
		{name: "trim surrounding whitespace", in: "  example.com  ", want: "example.com:22"},
		{name: "bare ipv6", in: "::1", want: "[::1]:22"},
		{name: "bracketed ipv6", in: "[::1]:2222", want: "[::1]:2222"},
		{name: "empty", in: "  ", wantErr: errorx.CodeMissingParam},
		{name: "invalid port", in: "host:abc", wantErr: errorx.CodeInvalidFormat},
		{name: "zero port", in: "host:0", wantErr: errorx.CodeInvalidFormat},
		{name: "port with plus sign", in: "host:+22", wantErr: errorx.CodeInvalidFormat},
		{name: "port with leading zero", in: "host:022", wantErr: errorx.CodeInvalidFormat},
		{name: "port out of range", in: "host:65536", wantErr: errorx.CodeInvalidFormat},
		{name: "empty port", in: "host:", wantErr: errorx.CodeInvalidFormat},
		{name: "scheme", in: "http://host", wantErr: errorx.CodeInvalidFormat},
		{name: "space before port", in: "host :22", wantErr: errorx.CodeInvalidFormat},
		{name: "tab before port", in: "host\t:22", wantErr: errorx.CodeInvalidFormat},
		{name: "space in host", in: "ho st:22", wantErr: errorx.CodeInvalidFormat},
		{name: "trailing dot", in: "example.com.", want: "example.com.:22"},
		{name: "query character in host", in: "host?x", wantErr: errorx.CodeInvalidFormat},
		{name: "fragment character in host", in: "host#x", wantErr: errorx.CodeInvalidFormat},
		{name: "at sign in host", in: "user@host", wantErr: errorx.CodeInvalidFormat},
		{name: "comma in host", in: "host,other", wantErr: errorx.CodeInvalidFormat},
		{name: "underscore in host", in: "host_name", wantErr: errorx.CodeInvalidFormat},
		{name: "ipv6 zone", in: "fe80::1%eth0", wantErr: errorx.CodeInvalidFormat},
		{name: "bracketed ipv6 zone", in: "[fe80::1%eth0]:22", wantErr: errorx.CodeInvalidFormat},
		{name: "bracketed ipv6 without port", in: "[::1]", wantErr: errorx.CodeInvalidFormat},
		{name: "empty dns label", in: "example..com", wantErr: errorx.CodeInvalidFormat},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeSSHAddr(tt.in)
			if tt.wantErr != 0 {
				require.Error(t, err)
				assert.True(t, errorx.IsCode(err, tt.wantErr), "unexpected error: %v", err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConnectionDeadline(t *testing.T) {
	before := time.Now()
	deadline := connectionDeadline(context.Background(), time.Second)
	assert.WithinDuration(t, before.Add(time.Second), deadline, 100*time.Millisecond)

	ctxDeadline := before.Add(200 * time.Millisecond)
	ctx, cancel := context.WithDeadline(context.Background(), ctxDeadline)
	defer cancel()
	assert.Equal(t, ctxDeadline, connectionDeadline(ctx, time.Second))
}

func TestResolveSSHAuth_PrivateKey(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	writePrivateKey(t, keyPath, "")

	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		PrivateKeyPath: keyPath,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, methods)
	require.NotNil(t, cleanup)
	cleanup()
}

func TestResolveSSHAuth_EncryptedPrivateKey(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	writePrivateKey(t, keyPath, "correct horse")

	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		PrivateKeyPath:       keyPath,
		PrivateKeyPassphrase: "correct horse",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, methods)
	cleanup()

	_, _, err = ResolveSSHAuth(context.Background(), SSHAuthConfig{
		PrivateKeyPath:       keyPath,
		PrivateKeyPassphrase: "wrong",
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
}

func TestResolveSSHAuth_ContinueOnPrivateKeyError(t *testing.T) {
	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		Password:                  "secret",
		PrivateKeyPath:            "/nonexistent/id_ed25519",
		ContinueOnPrivateKeyError: true,
	})
	require.NoError(t, err)
	assert.Len(t, methods, 2)
	cleanup()
}

func TestResolveSSHAuth_OnPrivateKeyError(t *testing.T) {
	var failedPath string
	var failedErr error

	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		Password:                  "secret",
		PrivateKeyPath:            "/nonexistent/id_ed25519",
		ContinueOnPrivateKeyError: true,
		OnPrivateKeyError: func(path string, err error) {
			failedPath = path
			failedErr = err
		},
	})
	require.NoError(t, err)
	require.Len(t, methods, 2)
	assert.Equal(t, "/nonexistent/id_ed25519", failedPath)
	assert.Error(t, failedErr)
	cleanup()
}

func TestResolveSSHAuth_OnPrivateKeyErrorNotCalledWhenFatal(t *testing.T) {
	called := false

	_, _, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		PrivateKeyPath: "/nonexistent/id_ed25519",
		OnPrivateKeyError: func(string, error) {
			called = true
		},
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
	assert.False(t, called)
}

func TestResolveSSHAuth_DefaultKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writePrivateKey(t, filepath.Join(home, ".ssh", "id_ed25519"), "")

	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		EnableDefaultKeys: true,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, methods)
	cleanup()
}

func TestResolveSSHAuth_DefaultKeyError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".ssh", "id_ed25519"), 0o700))

	var failedPath string
	var failedErr error
	_, _, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		EnableDefaultKeys: true,
		OnDefaultKeyError: func(path string, err error) {
			failedPath = path
			failedErr = err
		},
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
	assert.NotEmpty(t, failedPath)
	assert.Error(t, failedErr)
}

func TestResolveSSHAuth_Password(t *testing.T) {
	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		Password: "secret",
	})
	require.NoError(t, err)
	// Password authentication plus the keyboard-interactive fallback.
	assert.Len(t, methods, 2)
	cleanup()
}

func TestResolveSSHAuth_CanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	methods, cleanup, err := ResolveSSHAuth(ctx, SSHAuthConfig{
		Password: "secret",
	})
	require.Error(t, err)
	assert.Nil(t, methods)
	require.NotNil(t, cleanup)
	cleanup()
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, errorx.IsCode(err, errorx.CodeConfigError))
}

func TestResolveSSHAuth_NoCredentials(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")

	methods, _, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		EnableAgent:       true,
		EnableDefaultKeys: false,
	})
	require.Error(t, err)
	assert.Nil(t, methods)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
}

func TestResolveSSHAuth_OnAgentErrorNotCalledWithoutSocket(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")

	called := false
	methods, cleanup, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		Password:    "secret",
		EnableAgent: true,
		OnAgentError: func(string, error) {
			called = true
		},
	})
	require.NoError(t, err)
	assert.Len(t, methods, 2)
	assert.False(t, called)
	cleanup()
}

func TestResolveSSHAuth_MissingPrivateKey(t *testing.T) {
	methods, _, err := ResolveSSHAuth(context.Background(), SSHAuthConfig{
		PrivateKeyPath: "/nonexistent/id_ed25519",
	})
	require.Error(t, err)
	assert.Nil(t, methods)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
}

func TestKeyboardInteractiveChallenge(t *testing.T) {
	challenge := keyboardInteractiveChallenge("secret")

	answers, err := challenge("", "", []string{"Password:"}, []bool{false})
	require.NoError(t, err)
	assert.Equal(t, []string{"secret"}, answers)

	_, err = challenge("", "", []string{"Password:", "OTP:"}, []bool{false, false})
	require.Error(t, err)

	_, err = challenge("", "", []string{"Password:"}, []bool{true})
	require.Error(t, err)
}

func TestRunSSHCommand_NilClient(t *testing.T) {
	err := RunSSHCommand(context.Background(), nil, "whoami", nil, nil, nil)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeInvalidParam))
}

func TestParseHostKey_InvalidFormat(t *testing.T) {
	_, err := ParseHostKey("not-a-key")
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeInvalidFormat))
}

func TestDialSSH_NilHostKeyCallback(t *testing.T) {
	_, err := DialSSH(context.Background(), SSHConfig{
		Addr:        "127.0.0.1:22",
		User:        "tester",
		AuthMethods: []ssh.AuthMethod{ssh.Password("secret")},
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
}

func TestSSHConfig_NilHostKeyCallbackFailsClosed(t *testing.T) {
	cfg := SSHConfig{}.withDefaults()
	require.NotNil(t, cfg.HostKeyCallback)
	err := cfg.HostKeyCallback("example.com:22", nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "主机密钥")
}
