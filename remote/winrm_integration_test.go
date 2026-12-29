package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keron-8620/go-pkg/errorx"
)

// WinRM SOAP responses below mirror the subset of the WS-Management protocol
// used by masterzen/winrm: open shell, execute command, receive output and
// delete shell. The test server never touches a real Windows host.
const (
	winrmCreateShellResponse = `<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:rsp="http://schemas.microsoft.com/wbem/wsman/1/windows/shell">
  <s:Header><a:Action>http://schemas.xmlsoap.org/ws/2004/09/transfer/CreateResponse</a:Action></s:Header>
  <s:Body><rsp:Shell><rsp:ShellId>shell-1</rsp:ShellId></rsp:Shell></s:Body>
</s:Envelope>`

	winrmExecuteCommandResponse = `<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:rsp="http://schemas.microsoft.com/wbem/wsman/1/windows/shell">
  <s:Header><a:Action>http://schemas.microsoft.com/wbem/wsman/1/windows/shell/CommandResponse</a:Action></s:Header>
  <s:Body><rsp:CommandResponse><rsp:CommandId>command-1</rsp:CommandId></rsp:CommandResponse></s:Body>
</s:Envelope>`
)

var winrmOutputResponse = `<?xml version="1.0" encoding="UTF-8"?>
<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:rsp="http://schemas.microsoft.com/wbem/wsman/1/windows/shell">
  <s:Header><a:Action>http://schemas.microsoft.com/wbem/wsman/1/windows/shell/ReceiveResponse</a:Action></s:Header>
  <s:Body>
    <rsp:ReceiveResponse>
      <rsp:Stream Name="stdout" CommandId="command-1">` + base64.StdEncoding.EncodeToString([]byte("fake-output\n")) + `</rsp:Stream>
      <rsp:Stream Name="stderr" CommandId="command-1">` + base64.StdEncoding.EncodeToString([]byte("fake-error\n")) + `</rsp:Stream>
      <rsp:CommandState CommandId="command-1" State="http://schemas.microsoft.com/wbem/wsman/1/windows/shell/CommandState/Done">
        <rsp:ExitCode>0</rsp:ExitCode>
      </rsp:CommandState>
    </rsp:ReceiveResponse>
  </s:Body>
</s:Envelope>`

// writeFakeWinRMResponse mirrors the SOAP responses of a WinRM host. It reports
// the handled action to record when record is non-nil.
func writeFakeWinRMResponse(w http.ResponseWriter, body []byte, record func(string)) bool {
	w.Header().Set("Content-Type", "application/soap+xml;charset=UTF-8")

	var action string
	switch {
	case bytes.Contains(body, []byte("transfer/Create")):
		action = "create"
		_, _ = io.WriteString(w, winrmCreateShellResponse)
	case bytes.Contains(body, []byte("shell/Command")):
		action = "command"
		_, _ = io.WriteString(w, winrmExecuteCommandResponse)
	case bytes.Contains(body, []byte("shell/Receive")):
		action = "receive"
		_, _ = io.WriteString(w, winrmOutputResponse)
	case bytes.Contains(body, []byte("transfer/Delete")):
		action = "delete"
		w.WriteHeader(http.StatusOK)
	default:
		return false
	}
	if record != nil {
		record(action)
	}
	return true
}

func TestWinRMRunAgainstFakeServer(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	record := func(action string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, action)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "admin" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !writeFakeWinRMResponse(w, body, record) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:              host,
		Port:              port,
		User:              "admin",
		Password:          "secret",
		Transport:         "basic",
		Timeout:           2 * time.Second,
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewWinRMClient: %v", err)
	}
	if got, want := EndpointAddress(host, port, false), "http://"+net.JoinHostPort(host, portText); got != want {
		t.Fatalf("EndpointAddress = %q, want %q", got, want)
	}
	if endpoint.Port != port || endpoint.HTTPS {
		t.Fatalf("endpoint = %+v, want HTTP port %d", endpoint, port)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	exitCode, err := client.RunWithContext(ctx, "whoami", &stdout, &stderr)
	if err != nil {
		t.Fatalf("RunWithContext: %v", err)
	}
	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0", exitCode)
	}
	if got := stdout.String(); got != "fake-output\n" {
		t.Fatalf("stdout = %q, want fake-output", got)
	}
	if got := stderr.String(); got != "fake-error\n" {
		t.Fatalf("stderr = %q, want fake-error", got)
	}
	mu.Lock()
	observed := append([]string(nil), calls...)
	mu.Unlock()

	if len(observed) == 0 || observed[0] != "create" {
		t.Fatalf("SOAP call order = %v, want create first", observed)
	}
	joined := strings.Join(observed, ",")
	if !strings.Contains(joined, "receive") || !strings.Contains(joined, "delete") {
		t.Fatalf("SOAP calls = %v, want receive and delete", observed)
	}
}

func TestWinRMRunAgainstFakeTLSServer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "admin" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !writeFakeWinRMResponse(w, body, nil) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}

	caPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	})

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:      host,
		Port:      port,
		User:      "admin",
		Password:  "secret",
		Transport: "basic",
		UseTLS:    true,
		CACert:    caPEM,
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewWinRMClient: %v", err)
	}
	if !endpoint.HTTPS {
		t.Fatalf("endpoint = %+v, want HTTPS", endpoint)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	exitCode, err := client.RunWithContext(ctx, "whoami", &stdout, &stderr)
	if err != nil {
		t.Fatalf("RunWithContext over TLS: %v", err)
	}
	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0", exitCode)
	}
	if got := stdout.String(); got != "fake-output\n" {
		t.Fatalf("stdout = %q, want fake-output", got)
	}
	if got := stderr.String(); got != "fake-error\n" {
		t.Fatalf("stderr = %q, want fake-error", got)
	}
}

func TestWinRMRunWithClientCertificate(t *testing.T) {
	certPEM, keyPEM, caCert := generateTestClientCertificate(t)
	clientCAs := x509.NewCertPool()
	clientCAs.AddCert(caCert)

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "admin" || password != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !writeFakeWinRMResponse(w, body, nil) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	server.TLS = &tls.Config{
		ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs:  clientCAs,
	}
	server.StartTLS()
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	})

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:       host,
		Port:       port,
		User:       "admin",
		Password:   "secret",
		Transport:  "basic",
		UseTLS:     true,
		CACert:     caPEM,
		ClientCert: certPEM,
		ClientKey:  keyPEM,
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewWinRMClient: %v", err)
	}
	if !endpoint.HTTPS {
		t.Fatalf("endpoint = %+v, want HTTPS", endpoint)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	exitCode, err := client.RunWithContext(ctx, "whoami", &stdout, &stderr)
	if err != nil {
		t.Fatalf("RunWithContext with client certificate: %v", err)
	}
	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0", exitCode)
	}
	if got := stdout.String(); got != "fake-output\n" {
		t.Fatalf("stdout = %q, want fake-output", got)
	}
	if got := stderr.String(); got != "fake-error\n" {
		t.Fatalf("stderr = %q, want fake-error", got)
	}
}

func newWinRMTestClient(t *testing.T, serverURL string) *WinRMClient {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split test server address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	client, _, err := NewWinRMClient(WinRMConfig{
		Host:              host,
		Port:              port,
		User:              "admin",
		Password:          "secret",
		Transport:         "basic",
		Timeout:           2 * time.Second,
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatalf("NewWinRMClient: %v", err)
	}
	return client
}

func TestWinRMClientConvenienceMethods(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !writeFakeWinRMResponse(w, body, nil) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client := newWinRMTestClient(t, server.URL)
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t.Run("Run", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code, err := client.Run("whoami", &stdout, &stderr)
		if err != nil || code != 0 || stdout.String() != "fake-output\n" || stderr.String() != "fake-error\n" {
			t.Fatalf("Run: code=%d err=%v stdout=%q stderr=%q", code, err, stdout.String(), stderr.String())
		}
	})
	t.Run("RunWithString", func(t *testing.T) {
		stdout, stderr, code, err := client.RunWithString("whoami", "")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunWithString: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunWithContextWithString", func(t *testing.T) {
		stdout, stderr, code, err := client.RunWithContextWithString(ctx, "whoami", "ignored")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunWithContextWithString: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunCmdWithContext", func(t *testing.T) {
		stdout, stderr, code, err := client.RunCmdWithContext(ctx, "whoami")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunCmdWithContext: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunPSWithString", func(t *testing.T) {
		stdout, stderr, code, err := client.RunPSWithString("whoami", "")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunPSWithString: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunPSWithContextWithString", func(t *testing.T) {
		stdout, stderr, code, err := client.RunPSWithContextWithString(ctx, "whoami", "ignored")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunPSWithContextWithString: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunPSWithContext", func(t *testing.T) {
		stdout, stderr, code, err := client.RunPSWithContext(ctx, "whoami")
		if err != nil || code != 0 || stdout != "fake-output\n" || stderr != "fake-error\n" {
			t.Fatalf("RunPSWithContext: code=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
		}
	})
	t.Run("RunWithInput", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code, err := client.RunWithInput("whoami", &stdout, &stderr, strings.NewReader("input"))
		if err != nil || code != 0 || stdout.String() != "fake-output\n" || stderr.String() != "fake-error\n" {
			t.Fatalf("RunWithInput: code=%d err=%v stdout=%q stderr=%q", code, err, stdout.String(), stderr.String())
		}
	})
	t.Run("RunWithContextWithInput", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code, err := client.RunWithContextWithInput(ctx, "whoami", &stdout, &stderr, strings.NewReader("input"))
		if err != nil || code != 0 || stdout.String() != "fake-output\n" || stderr.String() != "fake-error\n" {
			t.Fatalf("RunWithContextWithInput: code=%d err=%v stdout=%q stderr=%q", code, err, stdout.String(), stderr.String())
		}
	})
}

func TestWinRMRunWithContextCancelAbortsInFlightReceive(t *testing.T) {
	var blockReceive atomic.Bool
	blockReceive.Store(true)
	receiveStarted := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if bytes.Contains(body, []byte("shell/Receive")) && blockReceive.Load() {
			select {
			case receiveStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		if !writeFakeWinRMResponse(w, body, nil) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	defer releaseAll()

	client := newWinRMTestClient(t, server.URL)
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	type runResult struct {
		code   int
		err    error
		stdout string
		stderr string
	}
	resultCh := make(chan runResult, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		code, err := client.RunWithContext(ctx, "whoami", &stdout, &stderr)
		resultCh <- runResult{code: code, err: err, stdout: stdout.String(), stderr: stderr.String()}
	}()

	select {
	case <-receiveStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not receive a blocked Receive request")
	}
	cancel()

	select {
	case res := <-resultCh:
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("RunWithContext error = %v, want context.Canceled", res.err)
		}
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1", res.code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunWithContext did not return after context cancellation")
	}

	// Cancellation must not poison the client: the next operation runs on a
	// fresh connection and succeeds.
	blockReceive.Store(false)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	var stdout2, stderr2 bytes.Buffer
	code2, err := client.RunWithContext(ctx2, "whoami", &stdout2, &stderr2)
	if err != nil {
		t.Fatalf("RunWithContext after cancellation: %v", err)
	}
	if code2 != 0 || stdout2.String() != "fake-output\n" || stderr2.String() != "fake-error\n" {
		t.Fatalf("after cancellation: code=%d stdout=%q stderr=%q", code2, stdout2.String(), stderr2.String())
	}
}

func TestWinRMRunWithContextAlreadyDone(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newWinRMTestClient(t, server.URL)
	defer func() { _ = client.Close() }()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	tests := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "canceled", ctx: canceled, want: context.Canceled},
		{name: "deadline exceeded", ctx: expired, want: context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := client.RunWithContext(tt.ctx, "whoami", io.Discard, io.Discard)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("server requests = %d, want 0", got)
	}
}

func TestWinRMClientClose(t *testing.T) {
	closed := make(chan struct{}, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !writeFakeWinRMResponse(w, body, nil) {
			http.Error(w, "unexpected SOAP action", http.StatusBadRequest)
		}
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	server.Start()
	defer server.Close()

	client := newWinRMTestClient(t, server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if code, err := client.RunWithContext(ctx, "whoami", io.Discard, io.Discard); err != nil || code != 0 {
		t.Fatalf("RunWithContext: code=%d err=%v", code, err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not close the idle WinRM connection")
	}

	code, err := client.RunWithContext(context.Background(), "whoami", io.Discard, io.Discard)
	if err == nil || !errorx.IsCode(err, errorx.CodeConfigError) {
		t.Fatalf("RunWithContext after Close: code=%d err=%v, want CodeConfigError", code, err)
	}
	if code != 1 {
		t.Fatalf("exit code after Close = %d, want 1", code)
	}
}

func TestWinRMClientRejectsNilContext(t *testing.T) {
	client := newWinRMTestClient(t, "http://127.0.0.1:5985")
	defer func() { _ = client.Close() }()
	//nolint:staticcheck // explicit nil context must be rejected at runtime.
	code, err := client.RunWithContext(nil, "whoami", io.Discard, io.Discard)
	if err == nil || !errorx.IsCode(err, errorx.CodeInvalidParam) {
		t.Fatalf("RunWithContext(nil): code=%d err=%v, want CodeInvalidParam", code, err)
	}
}
