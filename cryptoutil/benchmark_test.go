package cryptoutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"testing"
)

// benchData returns n random bytes, failing the benchmark on entropy errors.
func benchData(b *testing.B, n int) []byte {
	b.Helper()
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		b.Fatalf("rand.Read: %v", err)
	}
	return data
}

func BenchmarkAESGCMEncrypt64KiB(b *testing.B) {
	aead, err := NewAESGCMCipher(make([]byte, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 64*1024)
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := aead.Encrypt(plaintext); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAESGCMDecrypt64KiB(b *testing.B) {
	aead, err := NewAESGCMCipher(make([]byte, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 64*1024)
	ciphertext, err := aead.Encrypt(plaintext)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := aead.Decrypt(ciphertext); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkXChaCha20Poly1305Encrypt64KiB(b *testing.B) {
	aead, err := NewXChaCha20Poly1305Cipher(make([]byte, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 64*1024)
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := aead.Encrypt(plaintext); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkXChaCha20Poly1305Decrypt64KiB(b *testing.B) {
	aead, err := NewXChaCha20Poly1305Cipher(make([]byte, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 64*1024)
	ciphertext, err := aead.Encrypt(plaintext)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := aead.Decrypt(ciphertext); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSHA256String1KiB(b *testing.B) {
	h := NewSHA256Hasher()
	data := benchData(b, 1024)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Hash(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHMACSHA256Verify1KiB(b *testing.B) {
	h, err := NewHMACHasher(benchData(b, 32), HMACSHA256)
	if err != nil {
		b.Fatal(err)
	}
	data := benchData(b, 1024)
	digest, err := h.Hash(data)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ok, err := h.Verify(data, digest); err != nil || !ok {
			b.Fatalf("verify: ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkHKDFSHA256(b *testing.B) {
	secret := benchData(b, 32)
	salt := benchData(b, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := HKDFSHA256(secret, salt, []byte("benchmark"), 32); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkScryptN14(b *testing.B) {
	h, err := NewScryptHasherWithParams(16, 1<<14, 8, 1, 32)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Hash([]byte("correct horse battery staple")); err != nil {
			b.Fatal(err)
		}
	}
}

// Argon2id memory is expressed in KiB: 16*1024 KiB = 16 MiB.
func BenchmarkArgon2id16MiB(b *testing.B) {
	h, err := NewArgon2idHasherWithParams(16*1024, 1, 1, 32, 16)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Hash([]byte("correct horse battery staple")); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBcryptCost10(b *testing.B) {
	h, err := NewBcryptHasher(10)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Hash([]byte("correct horse battery staple")); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncryptStream1MiB(b *testing.B) {
	enc, err := NewAESFileEncryptor(benchData(b, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 1<<20)
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out bytes.Buffer
		if err := enc.EncryptStream(context.Background(), bytes.NewReader(plaintext), &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecryptStream1MiB(b *testing.B) {
	enc, err := NewAESFileEncryptor(benchData(b, 32))
	if err != nil {
		b.Fatal(err)
	}
	plaintext := benchData(b, 1<<20)
	var ciphertext bytes.Buffer
	if err := enc.EncryptStream(context.Background(), bytes.NewReader(plaintext), &ciphertext); err != nil {
		b.Fatal(err)
	}
	blob := ciphertext.Bytes()
	b.SetBytes(int64(len(plaintext)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out bytes.Buffer
		if err := enc.DecryptStream(context.Background(), bytes.NewReader(blob), &out); err != nil {
			b.Fatal(err)
		}
	}
}
