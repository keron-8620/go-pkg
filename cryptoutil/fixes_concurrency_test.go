package cryptoutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

// passwordVerifier is the read-only surface shared by the password hashers.
type passwordVerifier interface {
	HashString(password string) (string, error)
	VerifyString(password, hash string) (bool, error)
}

// TestPasswordVerifiersConcurrent exercises shared hashers from many goroutines.
// The verifiers only read their configuration, so mixing correct and incorrect
// passwords in parallel must neither race (run with -race) nor leak state.
func TestPasswordVerifiersConcurrent(t *testing.T) {
	argon, err := NewArgon2idHasherWithParams(1024, 1, 1, 32, 16)
	require.NoError(t, err)
	scryptHasher, err := NewScryptHasherWithParams(16, 1024, 8, 1, 32)
	require.NoError(t, err)

	cases := []struct {
		name string
		h    passwordVerifier
	}{
		{"argon2id", argon},
		{"scrypt", scryptHasher},
		{"bcrypt", mustBcryptHasher(t, bcrypt.MinCost)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hash, err := tc.h.HashString("correct horse")
			require.NoError(t, err)

			const workers = 32
			var wg sync.WaitGroup
			errCh := make(chan error, workers)
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					ok, err := tc.h.VerifyString("correct horse", hash)
					if err != nil {
						errCh <- fmt.Errorf("correct password: %w", err)
						return
					}
					if !ok {
						errCh <- fmt.Errorf("correct password rejected")
						return
					}
					ok, err = tc.h.VerifyString(fmt.Sprintf("wrong-%d", i), hash)
					if err != nil {
						errCh <- fmt.Errorf("wrong password: %w", err)
						return
					}
					if ok {
						errCh <- fmt.Errorf("wrong password accepted")
					}
				}(i)
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				t.Error(err)
			}
		})
	}
}

// TestBcryptMaxCostConcurrent checks that the default ceiling and a raised
// migration ceiling can be used from multiple goroutines without interference.
func TestBcryptMaxCostConcurrent(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.DefaultCost)
	require.NoError(t, err)
	legacyCost15 := "$2a$15$" + string(bytes.Repeat([]byte("A"), 22)) + string(bytes.Repeat([]byte("B"), 31))

	defaultHasher := mustBcryptHasher(t, bcrypt.DefaultCost)
	migrating, err := NewBcryptHasherWithMaxCost(bcrypt.DefaultCost, 15)
	require.NoError(t, err)

	const workers = 16
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := defaultHasher.Verify([]byte("password"), []byte(legacyCost15)); !errors.Is(err, ErrInvalidParameter) {
				errCh <- fmt.Errorf("default ceiling: got %v, want ErrInvalidParameter", err)
			}
			ok, err := migrating.Verify([]byte("password"), hash)
			if err != nil {
				errCh <- fmt.Errorf("migrating ceiling: %w", err)
				return
			}
			if !ok {
				errCh <- fmt.Errorf("migrating ceiling rejected a valid cost-10 hash")
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

// TestFileEncryptorConcurrentContextBound encrypts different files in parallel
// with distinct context AAD values and verifies that each stream only opens under
// its own context. This covers the RWMutex-protected encryptor path and the AAD
// plumbing under concurrency.
func TestFileEncryptorConcurrentContextBound(t *testing.T) {
	ctx := context.Background()
	key, err := GenerateRandomBytes(32)
	require.NoError(t, err)
	fe, err := NewAESFileEncryptor(key)
	require.NoError(t, err)

	dir := t.TempDir()
	const files = 8
	var wg sync.WaitGroup
	errCh := make(chan error, files*2)
	for i := 0; i < files; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte('a' + i)}, 200*1024)
			src := filepath.Join(dir, fmt.Sprintf("src-%d", i))
			enc := filepath.Join(dir, fmt.Sprintf("enc-%d", i))
			dec := filepath.Join(dir, fmt.Sprintf("dec-%d", i))
			aad := []byte(fmt.Sprintf("file-%d", i))
			if err := os.WriteFile(src, payload, 0600); err != nil {
				errCh <- err
				return
			}
			if err := fe.EncryptFileWithAAD(ctx, src, enc, aad); err != nil {
				errCh <- fmt.Errorf("encrypt file %d: %w", i, err)
				return
			}
			if err := fe.DecryptFileWithAAD(ctx, enc, dec, aad); err != nil {
				errCh <- fmt.Errorf("decrypt file %d: %w", i, err)
				return
			}
			got, err := os.ReadFile(dec)
			if err != nil {
				errCh <- err
				return
			}
			if !bytes.Equal(got, payload) {
				errCh <- fmt.Errorf("file %d: decrypted payload differs", i)
			}

			wrong := filepath.Join(dir, fmt.Sprintf("bad-%d", i))
			err = fe.DecryptFileWithAAD(ctx, enc, wrong, []byte("different-context"))
			if err == nil {
				errCh <- fmt.Errorf("file %d: wrong context was accepted", i)
			} else if !errors.Is(err, ErrInvalidCiphertext) {
				errCh <- fmt.Errorf("file %d: wrong context error = %v, want ErrInvalidCiphertext", i, err)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
