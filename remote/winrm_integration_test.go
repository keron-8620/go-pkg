package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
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
