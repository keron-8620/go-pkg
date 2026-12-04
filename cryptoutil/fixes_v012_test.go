package cryptoutil

import (
	"bytes"
	"context"
	"crypto"
	"encoding/base64"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// errInjectedIO simulates a transport/I/O failure that is unrelated to the
// cryptographic content of the data.
var errInjectedIO = errors.New("injected read failure")

// faultReader yields data until failAt bytes have been served, then fails with
// errInjectedIO. It reports (0, errInjectedIO) from the call that crosses the
// threshold, so a partial delivery can be simulated with a non-zero failAt.
type faultReader struct {
	data   []byte
	off    int
	failAt int
}

func (r *faultReader) Read(p []byte) (int, error) {
	if r.off >= r.failAt {
		return 0, errInjectedIO
	}
	if remaining := r.failAt - r.off; remaining < len(p) {
		p = p[:remaining]
	}
	if available := len(r.data) - r.off; available < len(p) {
		p = p[:available]
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}

// failingDecrypter is a crypto.Decrypter backend (KMS/HSM stand-in) that fails
// with a transport-style error.
type failingDecrypter struct{}

func (failingDecrypter) Public() crypto.PublicKey { return nil }

func (failingDecrypter) Decrypt(rand io.Reader, msg []byte, opts crypto.DecrypterOpts) ([]byte, error) {
	return nil, errInjectedIO
}

// TestDecryptHelpersClassifyBase64Failures locks the 0.1.2 contract:
// Base64-decoding failures on decrypt helpers are ErrInvalidCiphertext, while
// Base64-decoding failures on signature verification helpers are malformed
// caller input (ErrInvalidParameter), not authentication failures.
func TestDecryptHelpersClassifyBase64Failures(t *testing.T) {
	priv, pub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	_, err = DecryptOAEPString(priv, "!!! not base64 !!!", nil)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrInvalidCiphertext)
	require.NotErrorIs(t, err, ErrInvalidParameter)

	ok, err := VerifyStringSignature(pub, crypto.SHA256, "payload", "!!! not base64 !!!", nil)
	require.False(t, ok)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrInvalidParameter)
	require.NotErrorIs(t, err, ErrInvalidCiphertext)
}

// TestOAEPDecryptionFailureCarriesSentinel locks the 0.1.2 contract: RSA-OAEP
// decryption with a local *rsa.PrivateKey is deterministic, so a failure is
// classified as ErrInvalidCiphertext.
func TestOAEPDecryptionFailureCarriesSentinel(t *testing.T) {
	_, wrongPub, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)
	wrongPriv, _, err := GenerateRSAKeyPair(2048)
	require.NoError(t, err)

	ciphertext, err := EncryptOAEPWithHash(wrongPub, crypto.SHA256, []byte("secret"), nil)
	require.NoError(t, err)

	_, err = DecryptOAEPWithHash(wrongPriv, crypto.SHA256, ciphertext, nil)
	require.ErrorIs(t, err, ErrInvalidCiphertext)

	_, err = DecryptOAEPString(wrongPriv, base64.StdEncoding.EncodeToString(ciphertext), nil)
	require.ErrorIs(t, err, ErrInvalidCiphertext)
}

// TestOAEPDecrypterBackendErrorsKeepChain locks the other half of the contract:
// errors from a crypto.Decrypter backend (KMS/HSM) may be transient, so they
// are not classified as ErrInvalidCiphertext and keep their own chain.
func TestOAEPDecrypterBackendErrorsKeepChain(t *testing.T) {
	_, err := DecryptOAEPWithHash(failingDecrypter{}, crypto.SHA256, []byte("ciphertext"), nil)
	require.ErrorIs(t, err, errInjectedIO)
	require.NotErrorIs(t, err, ErrInvalidCiphertext)
}

// TestStreamIOErrorsAreNotClassifiedAsInvalidCiphertext locks the 0.1.2
// contract for the file stream: only an EOF that truncates the stream is
// ErrInvalidCiphertext; a reader that fails with a real I/O error keeps that
// error's chain.
func TestStreamIOErrorsAreNotClassifiedAsInvalidCiphertext(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	fe, err := NewAESFileEncryptor(key)
	require.NoError(t, err)

	var ciphertext bytes.Buffer
	require.NoError(t, fe.EncryptStream(context.Background(), bytes.NewReader([]byte("hello, stream")), &ciphertext))
	stream := ciphertext.Bytes()

	// Header read fails with a transport error.
	err = fe.DecryptStream(context.Background(), &faultReader{data: stream, failAt: 0}, io.Discard)
	require.ErrorIs(t, err, errInjectedIO)
	require.NotErrorIs(t, err, ErrInvalidCiphertext)

	// Payload read fails after a complete header and frame header.
	err = fe.DecryptStream(context.Background(), &faultReader{data: stream, failAt: FileHeaderSize + 5}, io.Discard)
	require.ErrorIs(t, err, errInjectedIO)
	require.NotErrorIs(t, err, ErrInvalidCiphertext)

	// Plain truncation (EOF) is still an invalid ciphertext.
	err = fe.DecryptStream(context.Background(), bytes.NewReader(stream[:10]), io.Discard)
	require.ErrorIs(t, err, ErrInvalidCiphertext)

	err = fe.DecryptStream(context.Background(), bytes.NewReader(stream[:FileHeaderSize+5+10]), io.Discard)
	require.ErrorIs(t, err, ErrInvalidCiphertext)
}
