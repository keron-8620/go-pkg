package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/keron-8620/go-pkg/errorx"
)

func TestHostKeyMarshalParseFingerprint(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)

	line := MarshalHostKey(key)
	require.NotEmpty(t, line)
	assert.Contains(t, line, "ssh-ed25519")

	parsed, err := ParseHostKey(line)
	require.NoError(t, err)
	assert.Equal(t, line, MarshalHostKey(parsed))
	assert.Equal(t, ssh.FingerprintSHA256(key), HostKeyFingerprint(parsed))
	assert.NotEmpty(t, HostKeyFingerprint(key))
	assert.Empty(t, HostKeyFingerprint(nil))
	assert.Empty(t, MarshalHostKey(nil))

	_, err = ParseHostKey("")
	assert.Error(t, err)
	_, err = ParseHostKey("not-a-key")
	assert.Error(t, err)
}

func TestCaptureHostKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)

	var captured ssh.PublicKey
	callback := CaptureHostKey(&captured)
	require.NotNil(t, callback)

	require.NoError(t, callback("example.com:22", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 22}, key))
	assert.Equal(t, ssh.FingerprintSHA256(key), ssh.FingerprintSHA256(captured))
}

func TestCaptureHostKeyNilDestinationFailsClosed(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)

	callback := CaptureHostKey(nil)
	require.NotNil(t, callback)

	err = callback("example.com:22", nil, key)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeConfigError), "unexpected error: %v", err)
}

func TestCaptureHostKeyNilKeyFails(t *testing.T) {
	var captured ssh.PublicKey
	callback := CaptureHostKey(&captured)

	err := callback("example.com:22", nil, nil)
	require.Error(t, err)
	assert.True(t, errorx.IsCode(err, errorx.CodeSSHConnectionFailed), "unexpected error: %v", err)
	assert.Nil(t, captured)
}

func TestParseHostKeyRejectsNonCanonicalContent(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)
	line := strings.TrimSpace(MarshalHostKey(key))

	// Outer whitespace (including a trailing newline) remains accepted.
	parsed, err := ParseHostKey(" \n" + line + "\n ")
	require.NoError(t, err)
	assert.Equal(t, line, MarshalHostKey(parsed))

	tests := []struct {
		name  string
		value string
	}{
		{name: "options", value: "no-pty " + line},
		{name: "comment", value: line + " user@example.com"},
		{name: "multiple keys", value: line + "\n" + line},
		{name: "trailing line", value: line + "\nignored"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseHostKey(tt.value)
			require.Error(t, err)
			assert.True(t, errorx.IsCode(err, errorx.CodeInvalidFormat), "unexpected error: %v", err)
		})
	}
}
