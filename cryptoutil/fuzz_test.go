package cryptoutil

import (
	"bytes"
	"context"
	"errors"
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
	seeder, err := NewScryptHasherWithParams(16, 1024, 8, 1, 32)
	if err != nil {
		f.Fatalf("failed to build scrypt seeder hasher: %v", err)
	}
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

// knownStreamError reports whether err is one of the sentinel error families a
// stream decryptor may return for untrusted input. Every failure path in
// DecryptStream must classify into one of these; raw errors from io.ReadFull or
// the AEAD are not acceptable on the public surface.
func knownStreamError(err error) bool {
	return errors.Is(err, ErrInvalidCiphertext) ||
		errors.Is(err, ErrUnsupportedFormat) ||
		errors.Is(err, ErrKeyIDMismatch) ||
		errors.Is(err, ErrInvalidKey) ||
		errors.Is(err, ErrInvalidParameter)
}

// FuzzDecryptStream ensures arbitrary/truncated/trailing ciphertext never panics
// and that every failure is classified into a documented sentinel.
func FuzzDecryptStream(f *testing.F) {
	fe := newTestEncryptor(f)
	var ciphertext bytes.Buffer
	if err := fe.EncryptStream(context.Background(), bytes.NewReader([]byte("fuzz seed payload")), &ciphertext); err != nil {
		f.Fatalf("failed to build seed stream: %v", err)
	}
	headerSkeleton := make([]byte, FileHeaderSize)
	copy(headerSkeleton, FileMagic)
	headerSkeleton[4] = 0x01
	f.Add(ciphertext.Bytes())
	f.Add(append(ciphertext.Bytes(), 0x00))
	f.Add([]byte("not an encrypted stream"))
	f.Add([]byte(""))
	f.Add(headerSkeleton)
	f.Add(headerSkeleton[:len(headerSkeleton)-1])

	f.Fuzz(func(t *testing.T, data []byte) {
		enc := newTestEncryptor(t)
		var dst bytes.Buffer
		err := enc.DecryptStream(context.Background(), bytes.NewReader(data), &dst)
		if err != nil && !knownStreamError(err) {
			t.Fatalf("DecryptStream returned an unclassified error: %v", err)
		}
	})
}

// FuzzEncryptDecryptRoundTrip turns fuzz input into a real round trip: encrypt,
// decrypt, compare, then tamper and require rejection. It complements
// FuzzDecryptStream by exercising the writer and the authenticate-then-write path.
func FuzzEncryptDecryptRoundTrip(f *testing.F) {
	f.Add([]byte{}, []byte{})
	f.Add([]byte("hello"), []byte("ctx"))
	f.Add(bytes.Repeat([]byte("a"), FileChunkSize), []byte(""))
	f.Add(bytes.Repeat([]byte("b"), FileChunkSize+1), []byte("ctx-2"))

	f.Fuzz(func(t *testing.T, plaintext, contextAAD []byte) {
		if len(plaintext) > 3*FileChunkSize {
			plaintext = plaintext[:3*FileChunkSize]
		}
		if len(contextAAD) > 256 {
			contextAAD = contextAAD[:256]
		}
		fe := newTestEncryptor(t)

		var ciphertext bytes.Buffer
		if err := fe.EncryptStreamWithAAD(context.Background(), bytes.NewReader(plaintext), &ciphertext, contextAAD); err != nil {
			t.Fatalf("EncryptStreamWithAAD failed: %v", err)
		}

		var recovered bytes.Buffer
		if err := fe.DecryptStreamWithAAD(context.Background(), bytes.NewReader(ciphertext.Bytes()), &recovered, contextAAD); err != nil {
			t.Fatalf("round-trip decrypt failed: %v", err)
		}
		if !bytes.Equal(recovered.Bytes(), plaintext) {
			t.Fatalf("round-trip plaintext mismatch: got %d bytes, want %d", recovered.Len(), len(plaintext))
		}

		// Every ciphertext byte is authenticated; flipping any single byte must fail.
		stream := ciphertext.Bytes()
		tampered := append([]byte(nil), stream...)
		seedByte := byte(len(contextAAD) + 1)
		if len(plaintext) > 0 {
			seedByte = plaintext[0]
		}
		idx := int(seedByte) % len(tampered) // deterministic and in range
		tampered[idx] ^= 0xFF
		var scratch bytes.Buffer
		err := fe.DecryptStreamWithAAD(context.Background(), bytes.NewReader(tampered), &scratch, contextAAD)
		if err == nil {
			t.Fatalf("tampered stream accepted (flipped byte %d of %d)", idx, len(stream))
		}
		if !knownStreamError(err) {
			t.Fatalf("tamper rejection returned an unclassified error: %v", err)
		}

		// A non-empty context must be bound: decrypting without it must fail.
		if len(contextAAD) > 0 {
			scratch.Reset()
			err := fe.DecryptStream(context.Background(), bytes.NewReader(stream), &scratch)
			if err == nil {
				t.Fatal("stream with context-bound AAD decrypted without the context")
			}
			if !knownStreamError(err) {
				t.Fatalf("context mismatch returned an unclassified error: %v", err)
			}
		}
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

// FuzzVerifyStringAmbiguous ensures ambiguous hash encodings never panic and that
// VerifyStringAuto classifies hex, base64, and arbitrary strings safely.
func FuzzVerifyStringAmbiguous(f *testing.F) {
	sha := NewSHA256Hasher()
	hexHash, err := sha.HashHex("data")
	if err != nil {
		f.Fatalf("failed to build seed hex hash: %v", err)
	}
	base64Hash, err := sha.HashBase64("data")
	if err != nil {
		f.Fatalf("failed to build seed base64 hash: %v", err)
	}
	f.Add([]byte(hexHash))
	f.Add([]byte(base64Hash))
	f.Add([]byte("!!!not-valid???"))
	f.Add([]byte{0x24, 0x41}) // raw bytes starting with '$'
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, hashInput []byte) {
		if len(hashInput) > 1024 {
			hashInput = hashInput[:1024]
		}
		_, _ = VerifyStringAuto(NewSHA256Hasher(), "data", string(hashInput))
	})
}
