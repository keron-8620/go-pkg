package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/keron-8620/go-pkg/errorx"
)

const (
	agentDialTimeout    = 5 * time.Second
	sessionDrainTimeout = 2 * time.Second
)

// SSHConfig describes one SSH connection attempt.
type SSHConfig struct {
	// Addr is the host:port pair to dial. The port may be omitted, in which
	// case DefaultSSHPort is used. IPv6 literals must be bracketed when a
	// port is supplied (for example "[::1]:22").
	Addr string
	// User is the SSH login user.
	User string
	// AuthMethods are tried in order by the SSH handshake. At least one is
	// required; use ResolveSSHAuth to build them from common credential
	// sources.
	AuthMethods []ssh.AuthMethod
	// Timeout bounds the total time for the TCP dial and the SSH handshake.
	// Zero means DefaultSSHTimeout.
	Timeout time.Duration
	// HostKeyCallback verifies the server host key. Nil fails closed: callers
	// must either pin a known key (ssh.FixedHostKey) or explicitly opt into
	// trust-on-first-use with CaptureHostKey.
	HostKeyCallback ssh.HostKeyCallback
}

func (c SSHConfig) withDefaults() SSHConfig {
	if c.Timeout <= 0 {
		c.Timeout = DefaultSSHTimeout
	}
	if c.HostKeyCallback == nil {
		c.HostKeyCallback = func(hostname string, _ net.Addr, _ ssh.PublicKey) error {
			return Registry.Errorf(errorx.CodeConfigError, "拒绝连接 %s：未配置 SSH 主机密钥校验", hostname)
		}
	}
	return c
}

func normalizeSSHAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", Registry.New(errorx.CodeMissingParam, "SSH地址不能为空")
	}

	if host, port, err := net.SplitHostPort(addr); err == nil {
		if err := validateSSHHost(host); err != nil {
			return "", err
		}
		if err := validateSSHPort(port); err != nil {
			return "", err
		}
		return net.JoinHostPort(host, port), nil
	}

	// A bare IPv6 literal is valid host input even though SplitHostPort
	// reports "too many colons".
	if ip, err := netip.ParseAddr(addr); err == nil {
		if ip.Zone() != "" {
			return "", Registry.Errorf(errorx.CodeInvalidFormat,
				"SSH主机不支持带区域标识的IPv6地址: %q", addr)
		}
		return net.JoinHostPort(addr, strconv.Itoa(DefaultSSHPort)), nil
	}
	if strings.ContainsAny(addr, ":[]") {
		return "", Registry.Errorf(errorx.CodeInvalidFormat,
			"SSH地址格式不正确: %s（IPv6 请使用 [地址]:端口）", addr)
	}
	if err := validateSSHHost(addr); err != nil {
		return "", err
	}
	return net.JoinHostPort(addr, strconv.Itoa(DefaultSSHPort)), nil
}

func validateSSHHost(host string) error {
	if host == "" {
		return Registry.New(errorx.CodeInvalidFormat, "SSH主机地址格式不正确: 主机不能为空")
	}
	if strings.ContainsAny(host, "/\\ \t\r\n") {
		return Registry.Errorf(errorx.CodeInvalidFormat, "SSH主机地址格式不正确: %q", host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return Registry.Errorf(errorx.CodeInvalidFormat,
				"SSH主机不支持带区域标识的IPv6地址: %q", host)
		}
		return nil
	}
	if strings.ContainsAny(host, ":[]") || !isValidHostname(host) {
		return Registry.Errorf(errorx.CodeInvalidFormat,
			"SSH主机地址格式不正确，只接受合法主机名或IP: %q", host)
	}
	return nil
}

func validateSSHPort(port string) error {
	if port == "" || port[0] == '0' {
		return Registry.Errorf(errorx.CodeInvalidFormat, "SSH端口不合法: %q", port)
	}
	value := 0
	for i := 0; i < len(port); i++ {
		c := port[i]
		if c < '0' || c > '9' {
			return Registry.Errorf(errorx.CodeInvalidFormat, "SSH端口不合法: %q", port)
		}
		value = value*10 + int(c-'0')
		if value > 65535 {
			return Registry.Errorf(errorx.CodeInvalidFormat, "SSH端口不合法: %q", port)
		}
	}
	return nil
}

// connectionDeadline combines the configured timeout with any earlier context
// deadline so the dial and handshake share one absolute deadline.
func connectionDeadline(ctx context.Context, timeout time.Duration) time.Time {
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	return deadline
}

// watchContextCancel closes conn when ctx is canceled. The returned function
// must be called exactly once after the handshake. It reports whether the
// context was already canceled, so the caller does not hand a closed
// connection back to the user.
func watchContextCancel(ctx context.Context, conn net.Conn) func() bool {
	var mu sync.Mutex
	finished := false
	done := make(chan struct{})

	go func() {
		select {
		case <-ctx.Done():
			mu.Lock()
			if !finished {
				_ = conn.Close()
			}
			mu.Unlock()
		case <-done:
		}
	}()

	return func() bool {
		mu.Lock()
		finished = true
		canceled := ctx.Err() != nil
		mu.Unlock()
		close(done)
		return canceled
	}
}

// DialSSH opens the TCP connection and performs the SSH handshake. The
// configured timeout, or an earlier context deadline, bounds both steps
// together; it is not reset between dialing and the handshake.
func DialSSH(ctx context.Context, cfg SSHConfig) (*ssh.Client, error) {
	addr, err := normalizeSSHAddr(cfg.Addr)
	if err != nil {
		return nil, err
	}
	user := strings.TrimSpace(cfg.User)
	if user == "" {
		return nil, Registry.New(errorx.CodeMissingParam, "SSH用户名不能为空")
	}
	if len(cfg.AuthMethods) == 0 {
		return nil, Registry.New(errorx.CodeMissingParam, "SSH认证方式不能为空")
	}
	// Checked before dialing (withDefaults would also install a fail-closed
	// callback) so a missing verifier is reported without a network round trip.
	if cfg.HostKeyCallback == nil {
		return nil, Registry.New(errorx.CodeConfigError, "未配置 SSH 主机密钥校验，拒绝连接")
	}
	cfg = cfg.withDefaults()
	cfg.User = user

	deadline := connectionDeadline(ctx, cfg.Timeout)
	dialer := &net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, Registry.Wrapf(err, errorx.CodeSSHConnectionFailed, "SSH连接失败: %s", addr)
	}

	_ = conn.SetDeadline(deadline)

	// The handshake deadline on conn bounds this step; ssh.ClientConfig.Timeout
	// is only consulted by ssh.Dial, which this package does not use.
	clientCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            cfg.AuthMethods,
		HostKeyCallback: cfg.HostKeyCallback,
	}

	stopWatching := watchContextCancel(ctx, conn)
	sshConn, chans, reqs, handshakeErr := ssh.NewClientConn(conn, addr, clientCfg)
	canceled := stopWatching()
	if handshakeErr != nil {
		_ = conn.Close()
		if canceled {
			return nil, ctx.Err()
		}
		return nil, Registry.Wrapf(handshakeErr, errorx.CodeSSHConnectionFailed, "SSH握手失败: %s", addr)
	}
	if canceled {
		_ = conn.Close()
		return nil, ctx.Err()
	}
	_ = conn.SetDeadline(time.Time{})

	return ssh.NewClient(sshConn, chans, reqs), nil
}

// ProbeSSHHostKey performs only the SSH transport handshake and returns the
// server host key. It intentionally sends no authentication credential: the
// client stops after key exchange ("none" auth), so a MITM cannot capture a
// password or public-key signature from the probe. A transport-level error is
// ignored once the host key has been observed, because the expected failure is
// the server rejecting the unauthenticated session. The user may be empty when
// only the host key is needed.
func ProbeSSHHostKey(ctx context.Context, addr, user string, timeout time.Duration) (ssh.PublicKey, error) {
	addr, err := normalizeSSHAddr(addr)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = DefaultSSHTimeout
	}

	deadline := connectionDeadline(ctx, timeout)
	dialer := &net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, Registry.Wrapf(err, errorx.CodeSSHConnectionFailed, "SSH连接失败: %s", addr)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(deadline)

	var captured ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User:            user,
		HostKeyCallback: CaptureHostKey(&captured),
	}
	stopWatching := watchContextCancel(ctx, conn)
	sshConn, chans, reqs, handshakeErr := ssh.NewClientConn(conn, addr, cfg)
	canceled := stopWatching()
	if canceled {
		return nil, ctx.Err()
	}
	if handshakeErr != nil {
		if captured == nil {
			return nil, Registry.Wrapf(handshakeErr, errorx.CodeSSHConnectionFailed, "SSH握手失败: %s", addr)
		}
	} else {
		_ = ssh.NewClient(sshConn, chans, reqs).Close()
	}
	if captured == nil {
		return nil, Registry.Errorf(errorx.CodeSSHConnectionFailed, "未获取到主机 %s 的 SSH 公钥", addr)
	}
	return captured, nil
}

// RunSSHCommand runs one command in a new SSH session, streaming stdin/stdout/
// stderr through the supplied readers and writers.
//
// Cancellation is honored while opening the session and while the command
// runs. It closes the session and the client so a goroutine blocked inside the
// SSH transport always unblocks; callers must not reuse the client afterwards.
// Sharing one client across concurrent calls is unsafe when any call may be
// canceled: cancellation closes the shared client and aborts every other
// session using it. Use separate SSH connections for concurrent work.
//
// Command failures are returned as-is so callers can inspect *ssh.ExitError
// with errors.As; the connection itself is already established at that point.
func RunSSHCommand(
	ctx context.Context,
	client *ssh.Client,
	command string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	if client == nil {
		return Registry.New(errorx.CodeInvalidParam, "SSH客户端不能为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	session, err := openSSHSession(ctx, client)
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()

	if stdin != nil {
		session.Stdin = stdin
	}
	if stdout != nil {
		session.Stdout = stdout
	}
	if stderr != nil {
		session.Stderr = stderr
	}

	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()

	select {
	case runErr := <-done:
		return runErr
	case <-ctx.Done():
		_ = session.Close()
		_ = client.Close()
		select {
		case runErr := <-done:
			_ = runErr // drain the result so the command goroutine can exit
		case <-time.After(sessionDrainTimeout):
		}
		return ctx.Err()
	}
}

// openSSHSession opens a session channel while honoring ctx. Opening a session
// is not context-aware in x/crypto/ssh, so cancellation closes the client to
// unblock the pending channel-open request.
func openSSHSession(ctx context.Context, client *ssh.Client) (*ssh.Session, error) {
	type result struct {
		session *ssh.Session
		err     error
	}

	results := make(chan result, 1)
	go func() {
		session, err := client.NewSession()
		results <- result{session: session, err: err}
	}()

	select {
	case <-ctx.Done():
		_ = client.Close()
		// Closing the client normally unblocks NewSession immediately; the
		// bounded wait only keeps a late session from being leaked.
		select {
		case res := <-results:
			if res.session != nil {
				_ = res.session.Close()
			}
		case <-time.After(sessionDrainTimeout):
		}
		return nil, ctx.Err()
	case res := <-results:
		if err := ctx.Err(); err != nil {
			if res.session != nil {
				_ = res.session.Close()
			}
			return nil, err
		}
		if res.err != nil {
			if res.session != nil {
				_ = res.session.Close()
			}
			return nil, Registry.Wrapf(res.err, errorx.CodeSSHConnectionFailed, "创建SSH会话失败")
		}
		if res.session == nil {
			return nil, Registry.New(errorx.CodeSSHConnectionFailed, "创建SSH会话失败")
		}
		return res.session, nil
	}
}

// RunSSHCommandCombined runs a command and returns its combined stdout/stderr.
// Unlike passing the same bytes.Buffer to RunSSHCommand for both streams, the
// internal writer serializes the two copy goroutines safely.
func RunSSHCommandCombined(ctx context.Context, client *ssh.Client, command string) ([]byte, error) {
	var combined combinedWriter
	err := RunSSHCommand(ctx, client, command, nil, &combined, &combined)
	return combined.Bytes(), err
}

type combinedWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *combinedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *combinedWriter) Bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
}

// SSHAuthConfig describes the credential sources to try for an SSH connection.
// Explicit credentials are always tried first, followed by the agent and the
// default user keys when enabled.
type SSHAuthConfig struct {
	// Password enables password and keyboard-interactive authentication.
	Password string
	// PrivateKeyPath enables public key authentication with the given key.
	PrivateKeyPath string
	// PrivateKeyPassphrase decrypts an encrypted private key.
	PrivateKeyPassphrase string
	// EnableAgent enables SSH agent authentication using SSH_AUTH_SOCK.
	EnableAgent bool
	// EnableDefaultKeys enables fallback keys under ~/.ssh.
	EnableDefaultKeys bool
	// ContinueOnPrivateKeyError keeps the remaining credential sources when
	// PrivateKeyPath cannot be loaded. By default an explicit key error fails
	// the whole resolution so a typo is not silently ignored.
	ContinueOnPrivateKeyError bool
	// OnDefaultKeyError, when non-nil, is called for default-key candidates
	// that exist but cannot be loaded (permissions, symlinks, parse errors).
	// Missing files are not reported.
	OnDefaultKeyError func(path string, err error)
	// OnPrivateKeyError, when non-nil, is called when the explicit
	// PrivateKeyPath cannot be loaded and ContinueOnPrivateKeyError allows
	// resolution to continue. Without this callback that failure is only
	// observable if every remaining credential source also fails.
	OnPrivateKeyError func(path string, err error)
	// OnAgentError, when non-nil, is called when EnableAgent is set and the
	// agent connection fails. Resolution continues with any other configured
	// credential sources. It is not called when SSH_AUTH_SOCK is empty.
	OnAgentError func(path string, err error)
}

// ResolveSSHAuth builds SSH authentication methods from common credential
// sources. The returned cleanup closes any SSH agent connection and must be
// called once the connection is no longer needed.
func ResolveSSHAuth(
	ctx context.Context,
	cfg SSHAuthConfig,
) ([]ssh.AuthMethod, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, func() {}, err
	}
	var methods []ssh.AuthMethod
	var closers []func()
	cleanup := func() {
		for _, closeFn := range closers {
			closeFn()
		}
	}

	if password := cfg.Password; password != "" {
		methods = append(methods, ssh.Password(password))
		// Some servers disable plain password auth and only offer
		// keyboard-interactive. Only a single non-echo prompt is answered;
		// multi-prompt challenges (for example OTP) fail instead of leaking
		// the password into every prompt.
		methods = append(methods, ssh.KeyboardInteractive(keyboardInteractiveChallenge(password)))
	}

	var privateKeyErr error
	if keyPath := strings.TrimSpace(cfg.PrivateKeyPath); keyPath != "" {
		signer, err := loadPrivateKey(keyPath, cfg.PrivateKeyPassphrase)
		if err != nil {
			wrapped := Registry.Wrapf(err, errorx.CodeConfigError,
				"加载SSH私钥失败: %s", keyPath)
			if !cfg.ContinueOnPrivateKeyError {
				cleanup()
				return nil, func() {}, wrapped
			}
			privateKeyErr = wrapped
			if cfg.OnPrivateKeyError != nil {
				cfg.OnPrivateKeyError(keyPath, err)
			}
		} else {
			methods = append(methods, ssh.PublicKeys(signer))
		}
	}

	var agentErr error
	if cfg.EnableAgent {
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			conn, err := dialAgent(ctx, sock)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					cleanup()
					return nil, func() {}, ctxErr
				}
				agentErr = err
				if cfg.OnAgentError != nil {
					cfg.OnAgentError(sock, err)
				}
			} else {
				methods = append(methods, ssh.PublicKeysCallback(agent.NewClient(conn).Signers))
				closers = append(closers, func() { _ = conn.Close() })
			}
		}
	}

	var defaultKeyErrs []string
	if cfg.EnableDefaultKeys {
		for _, keyPath := range defaultKeyPaths() {
			signer, err := loadPrivateKey(keyPath, "")
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					defaultKeyErrs = append(defaultKeyErrs, err.Error())
					if cfg.OnDefaultKeyError != nil {
						cfg.OnDefaultKeyError(keyPath, err)
					}
				}
				continue
			}
			methods = append(methods, ssh.PublicKeys(signer))
		}
	}

	if len(methods) == 0 {
		cleanup()
		if privateKeyErr != nil {
			return nil, func() {}, privateKeyErr
		}
		if agentErr != nil {
			return nil, func() {}, Registry.Wrapf(agentErr, errorx.CodeConfigError,
				"未找到可用的SSH认证方式，SSH agent连接失败")
		}
		message := "未找到可用的SSH认证方式，请配置密码、私钥或 SSH agent"
		if len(defaultKeyErrs) > 0 {
			message += "；默认密钥加载失败: " + strings.Join(defaultKeyErrs, "; ")
		}
		return nil, func() {}, Registry.New(errorx.CodeConfigError, message)
	}
	return methods, cleanup, nil
}

func keyboardInteractiveChallenge(password string) ssh.KeyboardInteractiveChallenge {
	return func(_, _ string, questions []string, echos []bool) ([]string, error) {
		if len(questions) != 1 || len(echos) != 1 || echos[0] {
			return nil, fmt.Errorf("SSH keyboard-interactive 仅支持单轮非回显密码认证")
		}
		return []string{password}, nil
	}
}

func loadPrivateKey(keyPath, passphrase string) (ssh.Signer, error) {
	data, err := readPrivateKeyFile(keyPath)
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		signer, err := ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("解析带口令的SSH私钥失败: %w", err)
		}
		return signer, nil
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("解析SSH私钥失败（如私钥带口令，请配置 passphrase）: %w", err)
	}
	return signer, nil
}

func defaultKeyPaths() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	names := []string{"id_ed25519", "id_ecdsa", "id_rsa"}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(home, ".ssh", name))
	}
	return paths
}

// MarshalHostKey renders a server host key as an authorized_keys line, which is
// the representation persisted with a managed host.
func MarshalHostKey(key ssh.PublicKey) string {
	if key == nil {
		return ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// ParseHostKey parses the single authorized_keys line produced by
// MarshalHostKey. Options, comments, additional lines and trailing content are
// rejected so a persisted host key cannot carry ignored authorization data.
func ParseHostKey(value string) (ssh.PublicKey, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, Registry.New(errorx.CodeMissingParam, "SSH主机密钥不能为空")
	}
	key, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(value))
	if err != nil {
		return nil, Registry.Wrapf(err, errorx.CodeInvalidFormat, "解析SSH主机密钥失败")
	}
	if len(options) > 0 || len(comment) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return nil, Registry.New(errorx.CodeInvalidFormat,
			"SSH主机密钥格式不正确：只接受单行主机公钥，不允许选项、注释或附加内容")
	}
	return key, nil
}

// HostKeyFingerprint returns the SHA256 fingerprint used for display and audit.
func HostKeyFingerprint(key ssh.PublicKey) string {
	if key == nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

// CaptureHostKey returns a callback that records the server host key and
// accepts it. It must only be used during first-time onboarding (trust on first
// use); later connections must verify against the captured key. A nil dst
// fails closed instead of silently accepting arbitrary host keys; tests that
// intentionally accept any key must use ssh.InsecureIgnoreHostKey explicitly.
func CaptureHostKey(dst *ssh.PublicKey) ssh.HostKeyCallback {
	return func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		if dst == nil {
			return Registry.New(errorx.CodeConfigError, "CaptureHostKey 需要非空的目标主机密钥指针")
		}
		if key == nil {
			return Registry.Errorf(errorx.CodeSSHConnectionFailed, "未从主机 %s 获取到 SSH 主机密钥", hostname)
		}
		*dst = key
		return nil
	}
}
