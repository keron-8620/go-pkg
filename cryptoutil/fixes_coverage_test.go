package cryptoutil

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestExtractPublicKeyVariants(t *testing.T) {
	if _, err := ExtractPublicKey(nil); err == nil {
		t.Fatal("nil private key must be rejected")
	}
	if _, err := ExtractPublicKey(42); err == nil {
		t.Fatal("non-signer private key must be rejected")
	}

	rsaPriv, _, err := GenerateRSAKeyPair(MinRSABits)
	if err != nil {
		t.Fatalf("GenerateRSAKeyPair: %v", err)
	}
	got, err := ExtractPublicKey(rsaPriv)
	if err != nil {
		t.Fatalf("ExtractPublicKey(rsa): %v", err)
	}
	if _, ok := got.(*rsa.PublicKey); !ok {
		t.Fatalf("ExtractPublicKey(rsa) returned %T", got)
	}

	ecPriv, _, err := GenerateECDSAKeyPair(elliptic.P256())
	if err != nil {
		t.Fatalf("GenerateECDSAKeyPair: %v", err)
	}
	if _, err := ExtractPublicKey(ecPriv); err != nil {
		t.Fatalf("ExtractPublicKey(ecdsa): %v", err)
	}

	edPriv, edPub, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair: %v", err)
	}
	got, err = ExtractPublicKey(edPriv)
	if err != nil {
		t.Fatalf("ExtractPublicKey(ed25519): %v", err)
	}
	if pub, ok := got.(ed25519.PublicKey); !ok || !pub.Equal(edPub) {
		t.Fatalf("ExtractPublicKey(ed25519) mismatch")
	}
}

func TestGenerateKeyPairValidation(t *testing.T) {
	if _, _, err := GenerateRSAKeyPair(1024); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("GenerateRSAKeyPair(1024): got %v", err)
	}
	if _, _, err := GenerateRSAKeyPair(MaxRSABits + 1); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("GenerateRSAKeyPair(too large): got %v", err)
	}
	if _, _, err := GenerateECDSAKeyPair(elliptic.P224()); err == nil || !strings.Contains(err.Error(), "unsupported ECDSA curve") {
		t.Fatalf("GenerateECDSAKeyPair(P224): got %v", err)
	}
}

func TestSigningConfigErrors(t *testing.T) {
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	digest := sha256.Sum256([]byte("config-error"))

	if _, err := SignPKCS1v15(small, crypto.SHA256, digest[:]); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("SignPKCS1v15(weak key): got %v", err)
	}
	if _, err := SignPSS(small, crypto.SHA256, digest[:], nil); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("SignPSS(weak key): got %v", err)
	}
	if _, err := Sign(small, crypto.SHA256, digest[:], nil); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("Sign(weak key): got %v", err)
	}
	if _, err := SignPKCS1v15(nil, crypto.SHA256, digest[:]); err == nil {
		t.Fatal("SignPKCS1v15(nil) must fail")
	}
	if _, err := SignPSS(nil, crypto.SHA256, digest[:], nil); err == nil {
		t.Fatal("SignPSS(nil) must fail")
	}
	if _, err := VerifyPKCS1v15(nil, crypto.SHA256, digest[:], nil); err == nil {
		t.Fatal("VerifyPKCS1v15(nil) must fail")
	}
	if _, err := VerifyPSS(nil, crypto.SHA256, digest[:], nil, nil); err == nil {
		t.Fatal("VerifyPSS(nil) must fail")
	}
	if _, err := VerifyPKCS1v15(&small.PublicKey, crypto.SHA256, digest[:], nil); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("VerifyPKCS1v15(weak key): got %v", err)
	}
	if _, err := VerifyPSS(&small.PublicKey, crypto.SHA256, digest[:], nil, nil); err == nil || !strings.Contains(err.Error(), "too weak") {
		t.Fatalf("VerifyPSS(weak key): got %v", err)
	}
	if _, err := SignECDSA(nil, digest[:]); err == nil {
		t.Fatal("SignECDSA(nil) must fail")
	}
	if _, err := SignEd25519(ed25519.PrivateKey(make([]byte, 10)), digest[:]); err == nil {
		t.Fatal("SignEd25519(short key) must fail")
	}
	if _, err := VerifyEd25519(ed25519.PublicKey(make([]byte, 10)), digest[:], nil); err == nil {
		t.Fatal("VerifyEd25519(short key) must fail")
	}
}

func TestPEMErrorAndFallbackPaths(t *testing.T) {
	if _, err := MarshalPrivateKeyPKCS8PEM(nil); err == nil {
		t.Fatal("MarshalPrivateKeyPKCS8PEM(nil) must fail")
	}
	if _, err := MarshalPrivateKeyPKCS8PEM(42); err == nil {
		t.Fatal("MarshalPrivateKeyPKCS8PEM(non-key) must fail")
	}
	if _, err := MarshalPublicKeyPKIXPEM(nil); err == nil {
		t.Fatal("MarshalPublicKeyPKIXPEM(nil) must fail")
	}
	if _, err := MarshalPublicKeyPKIXPEM(42); err == nil {
		t.Fatal("MarshalPublicKeyPKIXPEM(non-key) must fail")
	}
	if _, err := ParsePrivateKeyPEM([]byte("not a pem")); err == nil {
		t.Fatal("ParsePrivateKeyPEM(invalid PEM) must fail")
	}
	if _, err := ParsePublicKeyPEM([]byte("not a pem")); err == nil {
		t.Fatal("ParsePublicKeyPEM(invalid PEM) must fail")
	}
	if _, err := ParsePrivateKeyPEM(EncodePEM("PRIVATE KEY", []byte("junk"))); err == nil {
		t.Fatal("ParsePrivateKeyPEM(bad DER) must fail")
	}
	if _, err := ParsePublicKeyPEM(EncodePEM("PUBLIC KEY", []byte("junk"))); err == nil {
		t.Fatal("ParsePublicKeyPEM(bad DER) must fail")
	}

	priv, _, err := GenerateRSAKeyPair(MinRSABits)
	if err != nil {
		t.Fatalf("GenerateRSAKeyPair: %v", err)
	}
	pemBytes, err := MarshalPrivateKeyPKCS8PEM(priv)
	if err != nil {
		t.Fatalf("MarshalPrivateKeyPKCS8PEM: %v", err)
	}
	block, err := DecodePEM(pemBytes)
	if err != nil {
		t.Fatalf("DecodePEM: %v", err)
	}
	if _, err := ParsePrivateKeyPEM(EncodePEM("CUSTOM KEY", block.Bytes)); err != nil {
		t.Fatalf("ParsePrivateKeyPEM(custom label fallback): %v", err)
	}
	if _, err := ParsePrivateKeyPEM(EncodePEM("CUSTOM KEY", []byte("junk"))); err == nil {
		t.Fatal("ParsePrivateKeyPEM(custom label, bad DER) must fail")
	}

	pubPEM, err := MarshalPublicKeyPKIXPEM(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPublicKeyPKIXPEM: %v", err)
	}
	pubBlock, err := DecodePEM(pubPEM)
	if err != nil {
		t.Fatalf("DecodePEM: %v", err)
	}
	if _, err := ParsePublicKeyPEM(EncodePEM("CUSTOM PUBLIC", pubBlock.Bytes)); err != nil {
		t.Fatalf("ParsePublicKeyPEM(custom label fallback): %v", err)
	}
	if _, err := ParsePublicKeyPEM(EncodePEM("CUSTOM PUBLIC", []byte("junk"))); err == nil {
		t.Fatal("ParsePublicKeyPEM(custom label, bad DER) must fail")
	}
}

func TestSyncDirAndFileErrorPaths(t *testing.T) {
	if err := syncDir(t.TempDir()); err != nil {
		t.Fatalf("syncDir(existing dir): %v", err)
	}
	if err := syncDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("syncDir(missing dir) must fail")
	}

	enc := newTestEncryptor(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	if err := enc.EncryptFile(context.Background(), missing, filepath.Join(dir, "out.enc")); err == nil {
		t.Fatal("EncryptFile(missing source) must fail")
	}
	if err := enc.EncryptFile(context.Background(), dir, filepath.Join(dir, "out.enc")); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("EncryptFile(directory source): got %v", err)
	}
	if err := enc.DecryptFile(context.Background(), missing, filepath.Join(dir, "out.dec")); err == nil {
		t.Fatal("DecryptFile(missing source) must fail")
	}

	src := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := enc.EncryptFile(context.Background(), src, filepath.Join(dir, "no-such-dir", "out.enc")); err == nil {
		t.Fatal("EncryptFile(missing destination dir) must fail")
	}

	if _, err := ResolveKeyFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("ResolveKeyFile(missing) must fail")
	}
	linkDir := filepath.Join(dir, "dirlink")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveKeyFile(linkDir); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("ResolveKeyFile(symlink to dir): got %v", err)
	}
}

func TestUnreadableAndSymlinkErrorPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root; permission bits are not enforced")
	}

	dir := t.TempDir()
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "does-not-exist"), dangling); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveKeyFile(dangling); err == nil {
		t.Fatal("ResolveKeyFile(dangling symlink) must fail")
	}

	src := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(src, 0o600) })

	enc := newTestEncryptor(t)
	if err := enc.EncryptFile(context.Background(), src, filepath.Join(dir, "out.enc")); err == nil {
		t.Fatal("EncryptFile(unreadable source) must fail")
	}

	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })
	if err := syncDir(sub); err == nil {
		t.Fatal("syncDir(unreadable directory) must fail")
	}

	if runtime.GOOS == "linux" {
		if err := syncDir("/proc/self"); err == nil {
			t.Fatal("syncDir(/proc/self) should fail on Linux")
		}
	}
}
