package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/keron-8620/go-pkg/errorx"
)

func generateTestClientCertificate(t *testing.T) (certPEM, keyPEM []byte, cert *x509.Certificate) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "winrm-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	cert, err = x509.ParseCertificate(caDER)
	require.NoError(t, err)

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "winrm-test-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, cert, &clientKey.PublicKey, caKey)
	require.NoError(t, err)
	keyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	require.NoError(t, err)

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})
	certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})...)
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, cert
}

func TestNewWinRMClient_Defaults(t *testing.T) {
	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:              "127.0.0.1",
		User:              "Administrator",
		Password:          "secret",
		AllowInsecureHTTP: true,
	})
	require.NoError(t, err)
	require.NotNil(t, client)
	require.NotNil(t, endpoint)
	assert.Equal(t, "127.0.0.1", endpoint.Host)
	assert.Equal(t, DefaultWinRMHTTPPort, endpoint.Port)
	assert.False(t, endpoint.HTTPS)
	assert.Equal(t, DefaultWinRMTimeout, endpoint.Timeout)
}

func TestNewWinRMClient_TrimsHostWhitespace(t *testing.T) {
	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:              "  127.0.0.1  ",
		User:              "Administrator",
		Password:          "secret",
		AllowInsecureHTTP: true,
	})
	require.NoError(t, err)
	assert.NotNil(t, client)
	assert.Equal(t, "127.0.0.1", endpoint.Host)
}

func TestNewWinRMClient_TLSPortAndExplicitPort(t *testing.T) {
	t.Run("tls defaults to https port", func(t *testing.T) {
		_, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", UseTLS: true,
		})
		require.NoError(t, err)
		assert.Equal(t, DefaultWinRMHTTPSPort, endpoint.Port)
		assert.True(t, endpoint.HTTPS)
	})

	t.Run("explicit port wins", func(t *testing.T) {
		_, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", Port: 1234, AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.Equal(t, 1234, endpoint.Port)
		assert.False(t, endpoint.HTTPS)
	})

	t.Run("custom timeout", func(t *testing.T) {
		_, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", Timeout: 5 * time.Second,
			AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.Equal(t, 5*time.Second, endpoint.Timeout)
	})

	t.Run("insecure tls flag is applied", func(t *testing.T) {
		_, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", UseTLS: true, Insecure: true,
		})
		require.NoError(t, err)
		assert.True(t, endpoint.HTTPS)
		assert.True(t, endpoint.Insecure)
	})
}

func TestNewWinRMClient_Transports(t *testing.T) {
	t.Run("plaintext maps to basic", func(t *testing.T) {
		client, _, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", Transport: "plaintext",
			AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.NotNil(t, client)
	})

	t.Run("ntlm", func(t *testing.T) {
		client, _, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", Transport: "NTLM",
			AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.NotNil(t, client)
	})

	t.Run("credssp", func(t *testing.T) {
		client, _, err := NewWinRMClient(WinRMConfig{
			Host: "127.0.0.1", User: "u", Password: "p", Transport: "credssp",
			AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.NotNil(t, client)
	})

	t.Run("ipv6 host without brackets", func(t *testing.T) {
		_, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "::1", User: "u", Password: "p",
			AllowInsecureHTTP: true,
		})
		require.NoError(t, err)
		assert.Equal(t, "::1", endpoint.Host)
		assert.Equal(t, "http://[::1]:5985", EndpointAddress(endpoint.Host, endpoint.Port, endpoint.HTTPS))
	})

	t.Run("fqdn with trailing dot", func(t *testing.T) {
		client, endpoint, err := NewWinRMClient(WinRMConfig{
			Host: "winrm.example.com.", User: "u", Password: "p", UseTLS: true,
		})
		require.NoError(t, err)
		assert.NotNil(t, client)
		assert.Equal(t, "winrm.example.com.", endpoint.Host)
	})
}

func TestNewWinRMClient_CertAuthAllowsEmptyUser(t *testing.T) {
	certPEM, keyPEM, _ := generateTestClientCertificate(t)

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:       "127.0.0.1",
		Transport:  "cert",
		ClientCert: certPEM,
		ClientKey:  keyPEM,
	})
	require.NoError(t, err)
	assert.NotNil(t, client)
	assert.True(t, endpoint.HTTPS)
	assert.Equal(t, DefaultWinRMHTTPSPort, endpoint.Port)
}

func TestNewWinRMClient_ClientCertOnTLSTransport(t *testing.T) {
	certPEM, keyPEM, _ := generateTestClientCertificate(t)

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:       "127.0.0.1",
		User:       "u",
		Password:   "p",
		Transport:  "basic",
		UseTLS:     true,
		ClientCert: certPEM,
		ClientKey:  keyPEM,
	})
	require.NoError(t, err)
	assert.NotNil(t, client)
	require.NotNil(t, endpoint.TLSConfig)
	assert.Len(t, endpoint.TLSConfig.Certificates, 1)
	assert.Equal(t, certPEM, endpoint.Cert)
	assert.Equal(t, keyPEM, endpoint.Key)
}

func TestNewWinRMClient_ClientCertRequiresTLS(t *testing.T) {
	certPEM, keyPEM, _ := generateTestClientCertificate(t)

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host:              "127.0.0.1",
		User:              "u",
		Password:          "p",
		AllowInsecureHTTP: true,
		ClientCert:        certPEM,
		ClientKey:         keyPEM,
	})
	require.Error(t, err)
	assert.Nil(t, client)
	assert.Nil(t, endpoint)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError), "unexpected error: %v", err)
}

func TestNewWinRMClient_InsecureHTTPGuard(t *testing.T) {
	_, _, err := NewWinRMClient(WinRMConfig{
		Host: "127.0.0.1", User: "u", Password: "p",
	})
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError))
	assert.Contains(t, err.Error(), "AllowInsecureHTTP")

	client, endpoint, err := NewWinRMClient(WinRMConfig{
		Host: "127.0.0.1", User: "u", Password: "p", AllowInsecureHTTP: true,
	})
	require.NoError(t, err)
	assert.NotNil(t, client)
	assert.False(t, endpoint.HTTPS)
}

func TestNewWinRMClient_Errors(t *testing.T) {
	tests := []struct {
		name string
		cfg  WinRMConfig
		code errorx.BizCode
	}{
		{
			name: "missing host",
			cfg:  WinRMConfig{User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeMissingParam,
		},
		{
			name: "missing user",
			cfg:  WinRMConfig{Host: "127.0.0.1", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeMissingParam,
		},
		{
			name: "unsupported transport",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Password: "p", Transport: "unknown", AllowInsecureHTTP: true},
			code: errorx.CodeProtocolUnsupported,
		},
		{
			name: "kerberos unsupported",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Password: "p", Transport: "kerberos", AllowInsecureHTTP: true},
			code: errorx.CodeProtocolUnsupported,
		},
		{
			name: "negotiate unsupported",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Password: "p", Transport: "negotiate", AllowInsecureHTTP: true},
			code: errorx.CodeProtocolUnsupported,
		},
		{
			name: "bracketed ipv6 host",
			cfg:  WinRMConfig{Host: "[::1]", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "cert without certificates",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Transport: "cert"},
			code: errorx.CodeConfigError,
		},
		{
			name: "basic without password",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "ntlm without password",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Transport: "ntlm", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "invalid port",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Password: "p", Port: 70000, AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with scheme",
			cfg:  WinRMConfig{Host: "http://127.0.0.1", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with port",
			cfg:  WinRMConfig{Host: "127.0.0.1:5985", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with query",
			cfg:  WinRMConfig{Host: "127.0.0.1?x=1", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with fragment",
			cfg:  WinRMConfig{Host: "127.0.0.1#frag", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with userinfo",
			cfg:  WinRMConfig{Host: "user@127.0.0.1", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with trailing hyphen label",
			cfg:  WinRMConfig{Host: "bad-.example.com", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with empty label",
			cfg:  WinRMConfig{Host: "host..example.com", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "host with ipv6 zone",
			cfg:  WinRMConfig{Host: "fe80::1%eth0", User: "u", Password: "p", AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "invalid client cert without tls",
			cfg: WinRMConfig{
				Host: "127.0.0.1", User: "u", Password: "p",
				ClientCert: []byte("cert"), ClientKey: []byte("key"),
				AllowInsecureHTTP: true,
			},
			code: errorx.CodeConfigError,
		},
		{
			name: "invalid ca",
			cfg:  WinRMConfig{Host: "127.0.0.1", User: "u", Password: "p", CACert: []byte("not pem"), AllowInsecureHTTP: true},
			code: errorx.CodeConfigError,
		},
		{
			name: "invalid client cert",
			cfg: WinRMConfig{
				Host: "127.0.0.1", User: "u", Password: "p",
				ClientCert: []byte("cert"), ClientKey: []byte("key"),
				UseTLS: true,
			},
			code: errorx.CodeConfigError,
		},
		{
			name: "client cert without key",
			cfg: WinRMConfig{
				Host: "127.0.0.1", User: "u", Password: "p",
				UseTLS: true, ClientCert: []byte("cert"),
			},
			code: errorx.CodeConfigError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, endpoint, err := NewWinRMClient(tt.cfg)
			require.Error(t, err)
			assert.Nil(t, client)
			assert.Nil(t, endpoint)
			assert.True(t, errorx.IsCode(err, tt.code), "unexpected error: %v", err)
		})
	}
}

func TestEndpointAddress(t *testing.T) {
	assert.Equal(t, "http://127.0.0.1:5985", EndpointAddress("127.0.0.1", 5985, false))
	assert.Equal(t, "https://[::1]:5986", EndpointAddress("::1", 5986, true))
}
