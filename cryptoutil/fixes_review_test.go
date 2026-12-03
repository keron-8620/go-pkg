package cryptoutil

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNilBcryptHasherSafe covers the regression where Verify dereferenced a nil
// receiver while Hash already guarded against it. A nil hasher must return an
// error instead of panicking.
func TestNilBcryptHasherSafe(t *testing.T) {
	var h *BcryptHasher
	_, err := h.Hash([]byte("password"))
	require.Error(t, err)
	_, err = h.Verify([]byte("password"), []byte("$2a$10$abcdefghijklmnopqrstuv"))
	require.Error(t, err)
}

// TestSignatureOptionsRSAOnly verifies that RSA-only options are rejected for
// ECDSA and Ed25519 keys, rather than being silently ignored (which would let a
// caller believe a scheme constraint had been enforced).
func TestSignatureOptionsRSAOnly(t *testing.T) {
	digest := sha256.Sum256([]byte("options policy payload"))
	priv, pub, err := GenerateECDSAKeyPair(elliptic.P256())
	require.NoError(t, err)
	sig, err := SignECDSA(priv, digest[:])
	require.NoError(t, err)

	opts := &RSASignatureOptions{Scheme: RSASchemePSS}
	_, err = Sign(priv, crypto.SHA256, digest[:], opts)
	require.ErrorIs(t, err, ErrInvalidParameter)

	ok, err := VerifySignature(pub, crypto.SHA256, digest[:], sig, opts)
	require.ErrorIs(t, err, ErrInvalidParameter)
	require.False(t, ok)

	// No options (or nil options) must keep working for ECDSA.
	ok, err = VerifySignature(pub, crypto.SHA256, digest[:], sig, nil)
	require.NoError(t, err)
	require.True(t, ok)

	edPriv, edPub, err := GenerateEd25519KeyPair()
	require.NoError(t, err)
	message := []byte("ed25519 payload")
	edSig, err := Sign(edPriv, crypto.Hash(0), message, nil)
	require.NoError(t, err)

	_, err = Sign(edPriv, crypto.Hash(0), message, opts)
	require.ErrorIs(t, err, ErrInvalidParameter)
	ok, err = VerifySignature(edPub, crypto.Hash(0), message, edSig, opts)
	require.ErrorIs(t, err, ErrInvalidParameter)
	require.False(t, ok)
	ok, err = VerifySignature(edPub, crypto.Hash(0), message, edSig, nil)
	require.NoError(t, err)
	require.True(t, ok)
}

// namedCurve wraps the standard P-256 arithmetic but reports the P-256 name.
// Curve policy must be based on identity, not on the self-reported name.
type namedCurve struct{ elliptic.Curve }

func (c namedCurve) Params() *elliptic.CurveParams {
	params := *c.Curve.Params()
	params.Name = "P-256"
	return &params
}

func TestCustomCurveWithStandardNameRejected(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	digest := sha256.Sum256([]byte("custom curve payload"))
	sig, err := SignECDSA(priv, digest[:])
	require.NoError(t, err)

	pub := priv.PublicKey
	pub.Curve = namedCurve{elliptic.P256()}
	ok, err := VerifySignature(&pub, crypto.SHA256, digest[:], sig, nil)
	require.ErrorIs(t, err, ErrUnsupportedAlgorithm)
	require.False(t, ok)
}
