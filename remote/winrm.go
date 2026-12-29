package remote

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/masterzen/winrm"

	"github.com/keron-8620/go-pkg/errorx"
)

// WinRMConfig describes one WinRM client. Transport names match the values used
// by pywinrm/Ansible for ansible_winrm_transport.
type WinRMConfig struct {
	Host string
	Port int
	// User is the WinRM login user. Required for all transports except cert;
	// certificate authentication ignores it.
	User string
	// Password is required for basic, ntlm and credssp. It is not required
	// for cert authentication.
	Password string
	// UseTLS selects HTTPS. Cert authentication always forces TLS.
	UseTLS bool
	// AllowInsecureHTTP permits a non-TLS WinRM connection. With TLS
	// disabled, Basic credentials are sent as a reversible header and command
	// traffic is unencrypted; callers must opt in explicitly.
	AllowInsecureHTTP bool
	// Insecure skips server certificate validation.
	Insecure bool
	// CACert optionally verifies a private WinRM server certificate (PEM).
	CACert []byte
	// ClientCert and ClientKey are the mutual-TLS client certificate and key
	// (PEM). They are required when Transport is "cert" and are also applied
	// to the HTTPS transport for basic, ntlm, and credssp; UseTLS (or
	// Transport "cert") must be enabled when they are set.
	ClientCert []byte
	ClientKey  []byte
	// Transport is one of basic, plaintext, ntlm, cert, credssp. Empty means
	// basic. negotiate and kerberos are rejected because this package does not
	// implement Kerberos; use ntlm when NTLM authentication is intended.
	Transport string
	// Timeout bounds the wait for each WinRM HTTP response header. Zero means
	// DefaultWinRMTimeout. It does not bound the whole command; use a context
	// with a deadline with the Run*Context methods to bound a complete call.
	Timeout time.Duration
}

// NewWinRMClient builds a WinRM client and returns its endpoint so callers can
// log the effective scheme/host/port. It does not connect; the first command
// opens the shell. Call Close on the returned client when finished.
func NewWinRMClient(cfg WinRMConfig) (*WinRMClient, *winrm.Endpoint, error) {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return nil, nil, Registry.New(errorx.CodeMissingParam, "WinRM主机地址不能为空")
	}
	if err := validateWinRMHost(host); err != nil {
		return nil, nil, err
	}
	user := strings.TrimSpace(cfg.User)

	transport := strings.ToLower(strings.TrimSpace(cfg.Transport))
	switch transport {
	case "", "basic", "plaintext":
		transport = "basic"
	case "ntlm":
		transport = "ntlm"
	case "cert":
		if len(cfg.ClientCert) == 0 || len(cfg.ClientKey) == 0 {
			return nil, nil, Registry.New(errorx.CodeConfigError,
				"WinRM cert 认证需要配置客户端证书与私钥")
		}
	case "credssp":
	case "negotiate", "kerberos":
		return nil, nil, Registry.New(errorx.CodeProtocolUnsupported,
			"暂不支持 WinRM Kerberos/Negotiate 认证；如需 NTLM，请显式设置 Transport=\"ntlm\"")
	default:
		return nil, nil, Registry.Errorf(errorx.CodeProtocolUnsupported, "不支持的WinRM认证方式: %s", transport)
	}
	if transport != "cert" && user == "" {
		return nil, nil, Registry.New(errorx.CodeMissingParam, "WinRM用户名不能为空")
	}

	// Certificate authentication requires TLS and therefore defaults to the
	// HTTPS port when the caller did not pin a port.
	useTLS := cfg.UseTLS || transport == "cert"
	if !useTLS && !cfg.AllowInsecureHTTP {
		return nil, nil, Registry.New(errorx.CodeConfigError,
			"WinRM未启用TLS，凭据与命令内容可能被窃听；如确认在可信网络使用，请设置 AllowInsecureHTTP=true")
	}
	if len(cfg.ClientCert) > 0 && !useTLS {
		return nil, nil, Registry.New(errorx.CodeConfigError,
			"WinRM客户端证书需要启用 TLS，请设置 UseTLS=true 或使用 Transport=\"cert\"")
	}

	port := cfg.Port
	if port == 0 {
		if useTLS {
			port = DefaultWinRMHTTPSPort
		} else {
			port = DefaultWinRMHTTPPort
		}
	} else if port < 1 || port > 65535 {
		return nil, nil, Registry.Errorf(errorx.CodeConfigError, "WinRM端口不合法: %d", port)
	}

	if transport != "cert" && cfg.Password == "" {
		return nil, nil, Registry.Errorf(errorx.CodeConfigError, "WinRM认证方式 %s 需要配置密码", transport)
	}

	if err := validateWinRMTLSConfig(cfg); err != nil {
		return nil, nil, err
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultWinRMTimeout
	}

	endpoint := winrm.NewEndpoint(
		host,
		port,
		useTLS,
		cfg.Insecure,
		cfg.CACert,
		cfg.ClientCert,
		cfg.ClientKey,
		timeout,
	)
	if transport != "cert" && len(cfg.ClientCert) > 0 {
		cert, err := tls.X509KeyPair(cfg.ClientCert, cfg.ClientKey)
		if err != nil {
			return nil, nil, Registry.Wrapf(err, errorx.CodeConfigError,
				"WinRM客户端证书或私钥格式非法")
		}
		endpoint.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}}
	}

	client := &WinRMClient{
		sem:   make(chan struct{}, 1),
		conns: make(map[*winRMConn]struct{}),
	}
	dial := client.dial

	params := *winrm.DefaultParameters
	params.Dial = dial
	switch transport {
	case "basic":
		// The default winrm transport uses HTTP Basic authentication and
		// picks up params.Dial.
	case "ntlm":
		params.TransportDecorator = func() winrm.Transporter {
			return winrm.NewClientNTLMWithDial(dial)
		}
	case "cert":
		params.TransportDecorator = func() winrm.Transporter {
			return winrm.NewClientAuthRequestWithDial(dial)
		}
	case "credssp":
		params.TransportDecorator = func() winrm.Transporter {
			return winrm.NewClientCredSSPWithDial(dial)
		}
	}

	raw, err := winrm.NewClientWithParameters(endpoint, user, cfg.Password, &params)
	if err != nil {
		return nil, nil, Registry.Wrapf(err, errorx.CodeWinRMConnectionFailed,
			"创建WinRM客户端失败: %s", EndpointAddress(host, port, useTLS))
	}
	client.client = raw
	return client, endpoint, nil
}

func validateWinRMHost(host string) error {
	if host == "" {
		return Registry.New(errorx.CodeConfigError, "WinRM主机不能为空")
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, "/\\ \t\r\n") {
		return Registry.Errorf(errorx.CodeConfigError,
			"WinRM主机只接受主机名或IP，不要包含协议、路径或空白: %q", host)
	}
	if strings.ContainsAny(host, "[]") {
		return Registry.Errorf(errorx.CodeConfigError,
			"WinRM主机不要包含方括号，IPv6地址直接使用 ::1 形式: %q", host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return Registry.Errorf(errorx.CodeConfigError,
				"WinRM主机不支持带区域标识的IPv6地址: %q", host)
		}
		return nil
	}
	if strings.Contains(host, ":") {
		return Registry.Errorf(errorx.CodeConfigError,
			"WinRM主机包含冒号但不是合法IPv6地址；请不要包含端口，端口使用 Port 字段: %q", host)
	}
	if !isValidHostname(host) {
		return Registry.Errorf(errorx.CodeConfigError,
			"WinRM主机格式不正确，只接受合法主机名或IP: %q", host)
	}
	return nil
}

func validateWinRMTLSConfig(cfg WinRMConfig) error {
	if len(cfg.CACert) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(cfg.CACert) {
			return Registry.New(errorx.CodeConfigError, "WinRM CA 证书不是有效的 PEM")
		}
	}
	if (len(cfg.ClientCert) == 0) != (len(cfg.ClientKey) == 0) {
		return Registry.New(errorx.CodeConfigError, "WinRM客户端证书与私钥必须同时配置")
	}
	if len(cfg.ClientCert) > 0 {
		if _, err := tls.X509KeyPair(cfg.ClientCert, cfg.ClientKey); err != nil {
			return Registry.Wrapf(err, errorx.CodeConfigError, "WinRM客户端证书或私钥格式非法")
		}
	}
	return nil
}

// EndpointAddress renders the effective WinRM endpoint for logs and errors.
func EndpointAddress(host string, port int, useTLS bool) string {
	scheme := "http"
	if useTLS {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}
