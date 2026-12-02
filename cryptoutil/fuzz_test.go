package cryptoutil

import (
	"bytes"
	"context"
	"testing"
)

// FuzzArgon2idPHCVerify ensures malformed PHC parameter strings never panic and
// remain bounded by the DoS limits. Seeds use the cheapest allowed parameters.
func FuzzArgon2idPHCVerify(f *testing.F) {
	seeder, err := NewArgon2idHasherWithParams(MinArgon2Memory, MinArgon2Time, MinArgon2Threads, DefaultArgon2KeyLen, DefaultArgon2SaltLen)
	if err != nil {
		f.Fatalf("failed to build seed hasher: %v", err)
	}
	valid, err := seeder.Hash([]byte("correct horse battery staple"))
	if err != nil {
		f.Fatalf("failed to build seed hash: %v", err)
	}
	f.Add(valid)
	f.Add([]byte("$argon2id$v=19$m=1024,t=1,p=1$c2FsdA$aGFzaA"))
	f.Add([]byte("$argon2id$v=19$m=999999999,t=999,p=999$c2FsdA$aGFzaA"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, phc []byte) {
		if len(phc) > 512 {
			phc = phc[:512]
		}
		hasher := NewArgon2idHasher()
		_, _ = hasher.Verify([]byte("password"), phc)
	})
}

// FuzzScryptPHCVerify ensures malformed scrypt PHC strings are handled safely.
func FuzzScryptPHCVerify(f *testing.F) {
	seeder := NewScryptHasherWithParams(16, 1024, 8, 1, 32)
	valid, err := seeder.Hash([]byte("correct horse battery staple"))
	if err != nil {
		f.Fatalf("failed to build seed hash: %v", err)
	}
	f.Add(valid)
	f.Add([]byte("$scrypt$ln=10,r=8,p=1$c2FsdA$aGFzaA"))
	f.Add([]byte("$scrypt$ln=25,r=100,p=100$c2FsdA$aGFzaA"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, phc []byte) {
		if len(phc) > 512 {
			phc = phc[:512]
		}
		hasher := NewScryptHasher()
		_, _ = hasher.Verify([]byte("password"), phc)
	})
}

// FuzzDecryptStream ensures arbitrary/truncated/trailing ciphertext never panics.
func FuzzDecryptStream(f *testing.F) {
	fe := newTestEncryptor(f)
	var ciphertext bytes.Buffer
	if err := fe.EncryptStream(context.Background(), bytes.NewReader([]byte("fuzz seed payload")), &ciphertext); err != nil {
		f.Fatalf("failed to build seed stream: %v", err)
	}
	f.Add(ciphertext.Bytes())
	f.Add(append(ciphertext.Bytes(), 0x00))
	f.Add([]byte("not an encrypted stream"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		enc := newTestEncryptor(t)
		var dst bytes.Buffer
		_ = enc.DecryptStream(context.Background(), bytes.NewReader(data), &dst)
	})
}

// FuzzParsePrivateKeyPEM ensures arbitrary PEM input never panics.
func FuzzParsePrivateKeyPEM(f *testing.F) {
	f.Add([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"))
	f.Add([]byte("-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n"))
	f.Add([]byte("-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			data = data[:4096]
		}
		_, _ = ParsePrivateKeyPEM(data)
	})
}

// FuzzVerifyStringAmbiguous ensures ambiguous hash encodings never panic.
func FuzzVerifyStringAmbiguous(f *testing.F) {
	f.Add([]byte("YQ=="))
	f.Add([]byte("6161"))
	f.Add([]byte("!!!not-valid???"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, hashInput []byte) {
		if len(hashInput) > 1024 {
			hashInput = hashInput[:1024]
		}
		hasher, err := NewHMACHasher(bytes.Repeat([]byte{0x42}, 32), HMACSHA256)
		if err != nil {
			t.Fatalf("unexpected hasher error: %v", err)
		}
		_, _ = hasher.Verify([]byte("data"), hashInput)
	})
}
