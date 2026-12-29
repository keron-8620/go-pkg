package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/keron-8620/go-pkg/errorx"
)

type testSSHServer struct {
	addr    string
	hostKey ssh.PublicKey
}

// startTestSSHServer runs a minimal in-process SSH server. The handler receives
// the requested command and owns the session channel, so tests can exercise
// success, non-zero exit, stderr and timeout paths.
func startTestSSHServer(t *testing.T, handler func(command string, ch ssh.Channel)) *testSSHServer {
	t.Helper()

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(privateKey)
	require.NoError(t, err)

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestSSHConn(conn, cfg, handler)
		}
	}()

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)

	return &testSSHServer{
		addr:    net.JoinHostPort(host, portText),
		hostKey: signer.PublicKey(),
	}
}

func serveTestSSHConn(conn net.Conn, cfg *ssh.ServerConfig, handler func(string, ssh.Channel)) {
	defer func() { _ = conn.Close() }()

	_, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
			defer func() { _ = ch.Close() }()
			for req := range reqs {
				if req.Type != "exec" {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				var payload struct{ Command string }
				_ = ssh.Unmarshal(req.Payload, &payload)
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				handler(payload.Command, ch)
				return
			}
		}(channel, channelRequests)
	}
}

func sendExitStatus(ch ssh.Channel, status uint32) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: status}))
}

func dialTestSSH(t *testing.T, server *testSSHServer, callback ssh.HostKeyCallback) *ssh.Client {
	t.Helper()
	client, err := DialSSH(context.Background(), SSHConfig{
		Addr:            server.addr,
		User:            "tester",
		AuthMethods:     []ssh.AuthMethod{ssh.Password("secret")},
		HostKeyCallback: callback,
		Timeout:         2 * time.Second,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// startStalledSSHServer accepts the transport handshake and then keeps the
// connection without servicing channel-open requests, so tests can assert how
// callers behave when a peer stops responding mid-protocol.
func startStalledSSHServer(t *testing.T) *testSSHServer {
	t.Helper()

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(privateKey)
	require.NoError(t, err)

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		_, channels, requests, handshakeErr := ssh.NewServerConn(conn, cfg)
		if handshakeErr != nil {
			_ = conn.Close()
			return
		}
		go ssh.DiscardRequests(requests)
		for range channels {
			// Deliberately never accept: the client blocks opening a session.
		}
		_ = conn.Close()
	}()

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)

	return &testSSHServer{
		addr:    net.JoinHostPort(host, portText),
		hostKey: signer.PublicKey(),
	}
}

func TestRunSSHCommandSuccessAndExitStatus(t *testing.T) {
	server := startTestSSHServer(t, func(command string, ch ssh.Channel) {
		switch {
		case strings.Contains(command, "fail"):
			_, _ = ch.Write([]byte("boom\n"))
			sendExitStatus(ch, 7)
		case strings.Contains(command, "stderr"):
			_, _ = ch.Write([]byte("stdout\n"))
			_, _ = ch.Stderr().Write([]byte("stderr\n"))
			sendExitStatus(ch, 0)
		case strings.Contains(command, "stdin"):
			data := make([]byte, len("payload"))
			_, _ = io.ReadFull(ch, data)
			_, _ = ch.Write([]byte("stdin:" + string(data) + "\n"))
			sendExitStatus(ch, 0)
		default:
			_, _ = ch.Write([]byte("hello " + command + "\n"))
			sendExitStatus(ch, 0)
		}
	})
	client := dialTestSSH(t, server, ssh.InsecureIgnoreHostKey())

	t.Run("success", func(t *testing.T) {
		var out bytes.Buffer
		require.NoError(t, RunSSHCommand(context.Background(), client, "echo", nil, &out, nil))
		assert.Equal(t, "hello echo\n", out.String())
	})

	t.Run("non zero exit", func(t *testing.T) {
		var out bytes.Buffer
		err := RunSSHCommand(context.Background(), client, "fail", nil, &out, nil)
		require.Error(t, err)
		var exitErr *ssh.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 7, exitErr.ExitStatus())
		assert.Contains(t, out.String(), "boom")
	})

	t.Run("combined output", func(t *testing.T) {
		out, err := RunSSHCommandCombined(context.Background(), client, "stderr")
		require.NoError(t, err)
		assert.Contains(t, string(out), "stdout")
		assert.Contains(t, string(out), "stderr")
	})

	t.Run("stdin passthrough", func(t *testing.T) {
		var out bytes.Buffer
		require.NoError(t, RunSSHCommand(context.Background(), client, "stdin", strings.NewReader("payload"), &out, nil))
		assert.Equal(t, "stdin:payload\n", out.String())
	})
}

func TestRunSSHCommandTimeoutClosesSession(t *testing.T) {
	server := startTestSSHServer(t, func(_ string, ch ssh.Channel) {
		time.Sleep(500 * time.Millisecond)
		sendExitStatus(ch, 0)
	})
	client := dialTestSSH(t, server, ssh.InsecureIgnoreHostKey())

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := RunSSHCommand(ctx, client, "sleep", nil, nil, nil)
	elapsed := time.Since(started)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded), "got %v", err)
	assert.Less(t, elapsed, 2*time.Second, "timeout path must not wait for the command")
}

func TestRunSSHCommandCancellationDuringSessionOpen(t *testing.T) {
	server := startStalledSSHServer(t)
	client := dialTestSSH(t, server, ssh.InsecureIgnoreHostKey())

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := RunSSHCommand(ctx, client, "whoami", nil, nil, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.DeadlineExceeded), "got %v", err)
	assert.Less(t, time.Since(started), 2*time.Second)
}

func TestDialSSHContextCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		// The SSH client sends its banner and then waits for the server banner.
		// Keep the connection open until the client cancels and closes it.
		_, _ = io.Copy(io.Discard, conn)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	started := time.Now()
	_, err = DialSSH(ctx, SSHConfig{
		Addr:            listener.Addr().String(),
		User:            "tester",
		AuthMethods:     []ssh.AuthMethod{ssh.Password("secret")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled), "got %v", err)
	assert.Less(t, time.Since(started), 2*time.Second)
}

func TestProbeSSHHostKeyContextCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, conn)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	started := time.Now()
	_, err = ProbeSSHHostKey(ctx, listener.Addr().String(), "tester", 5*time.Second)
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled), "got %v", err)
	assert.Less(t, time.Since(started), 2*time.Second)
}

func TestRunSSHCommandClosedClient(t *testing.T) {
	server := startTestSSHServer(t, func(_ string, ch ssh.Channel) { sendExitStatus(ch, 0) })
	client := dialTestSSH(t, server, ssh.InsecureIgnoreHostKey())
	require.NoError(t, client.Close())

	err := RunSSHCommand(context.Background(), client, "whoami", nil, nil, nil)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed))
}

func TestProbeSSHHostKeyInvalidAddress(t *testing.T) {
	_, err := ProbeSSHHostKey(context.Background(), "host:not-a-port", "tester", time.Second)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeInvalidFormat))
}

func TestDialSSHHostKeyVerification(t *testing.T) {
	server := startTestSSHServer(t, func(_ string, ch ssh.Channel) { sendExitStatus(ch, 0) })

	t.Run("captured key matches server", func(t *testing.T) {
		var captured ssh.PublicKey
		client := dialTestSSH(t, server, CaptureHostKey(&captured))
		require.NotNil(t, captured)
		assert.Equal(t, server.hostKey.Marshal(), captured.Marshal())
		_ = client
	})

	t.Run("wrong pinned key is rejected", func(t *testing.T) {
		_, otherPrivate, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		otherSigner, err := ssh.NewSignerFromKey(otherPrivate)
		require.NoError(t, err)
		_, err = DialSSH(context.Background(), SSHConfig{
			Addr:            server.addr,
			User:            "tester",
			AuthMethods:     []ssh.AuthMethod{ssh.Password("secret")},
			HostKeyCallback: ssh.FixedHostKey(otherSigner.PublicKey()),
			Timeout:         2 * time.Second,
		})
		require.Error(t, err)
		assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed), "unexpected error: %v", err)
	})

	t.Run("nil callback fails closed", func(t *testing.T) {
		_, err := DialSSH(context.Background(), SSHConfig{
			Addr:        server.addr,
			User:        "tester",
			AuthMethods: []ssh.AuthMethod{ssh.Password("secret")},
			Timeout:     2 * time.Second,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "主机密钥")
	})
}

func TestProbeSSHHostKeyWithoutCredentials(t *testing.T) {
	server := startTestSSHServer(t, func(_ string, ch ssh.Channel) { sendExitStatus(ch, 0) })

	key, err := ProbeSSHHostKey(context.Background(), server.addr, "tester", 2*time.Second)
	require.NoError(t, err)
	assert.Equal(t, server.hostKey.Marshal(), key.Marshal())
}

// startSilentTCPServer accepts connections and reads the client's banner
// without ever sending a server banner, so the SSH handshake blocks until the
// client deadline or cancellation fires.
func startSilentTCPServer(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				_, _ = io.Copy(io.Discard, c)
			}(conn)
		}
	}()

	return listener.Addr().String()
}

func TestDialSSHHandshakeTimeout(t *testing.T) {
	addr := startSilentTCPServer(t)
	started := time.Now()

	_, err := DialSSH(context.Background(), SSHConfig{
		Addr:            addr,
		User:            "tester",
		AuthMethods:     []ssh.AuthMethod{ssh.Password("secret")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         150 * time.Millisecond,
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed), "unexpected error: %v", err)
	assert.Less(t, time.Since(started), time.Second)
}

func TestProbeSSHHostKeyHandshakeTimeout(t *testing.T) {
	addr := startSilentTCPServer(t)
	started := time.Now()

	_, err := ProbeSSHHostKey(context.Background(), addr, "tester", 150*time.Millisecond)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed), "unexpected error: %v", err)
	assert.Less(t, time.Since(started), time.Second)
}

func TestProbeSSHHostKeyNoHostKey(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			_ = conn.Close()
		}
	}()

	key, err := ProbeSSHHostKey(context.Background(), listener.Addr().String(), "tester", 2*time.Second)
	require.Error(t, err)
	assert.Nil(t, key)
	assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed), "unexpected error: %v", err)
}

func TestDialSSHTrimsUser(t *testing.T) {
	users := make(chan string, 1)
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(privateKey)
	require.NoError(t, err)

	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			users <- meta.User()
			return nil, nil
		},
	}
	serverCfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, channels, requests, handshakeErr := ssh.NewServerConn(conn, serverCfg)
		if handshakeErr != nil {
			return
		}
		go ssh.DiscardRequests(requests)
		for range channels {
		}
	}()

	client, err := DialSSH(context.Background(), SSHConfig{
		Addr:            listener.Addr().String(),
		User:            "  tester  ",
		AuthMethods:     []ssh.AuthMethod{ssh.Password("secret")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         2 * time.Second,
	})
	require.NoError(t, err)
	_ = client.Close()

	select {
	case got := <-users:
		assert.Equal(t, "tester", got)
	case <-time.After(time.Second):
		t.Fatal("server did not observe authentication attempt")
	}
}
