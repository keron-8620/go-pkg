package cryptoutil

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// knownAnswerVectors is the on-disk structure produced by testdata/gen_kat.py.
type knownAnswerVectors struct {
	Format       string           `json:"format"`
	Magic        string           `json:"magic"`
	Version      byte             `json:"version"`
	ChunkSize    int              `json:"chunk_size"`
	AEADOverhead int              `json:"aead_overhead"`
	HKDFInfo     string           `json:"hkdf_info"`
	Vectors      []knownAnswerVec `json:"vectors"`
}

type knownAnswerVec struct {
	Name            string `json:"name"`
	MasterKeyHex    string `json:"master_key_hex"`
	KeyIDHex        string `json:"key_id_hex"`
	KeyIDOverridden bool   `json:"key_id_overridden"`
	SaltHex         string `json:"salt_hex"`
	BaseNonceHex    string `json:"base_nonce_hex"`
	ContextAADHex   string `json:"context_aad_hex"`
	PlaintextB64    string `json:"plaintext_b64"`
	ChunkLengths    []int  `json:"chunk_lengths"`
	StreamB64       string `json:"stream_b64"`
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func mustBase64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	require.NoError(t, err)
	return b
}

func loadKnownAnswerVectors(t *testing.T) knownAnswerVectors {
	t.Helper()
	raw, err := os.ReadFile("testdata/fileformat_kat.json")
	require.NoError(t, err, "run: python3 testdata/gen_kat.py")
	var doc knownAnswerVectors
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc
}

// TestFileFormatKnownAnswers verifies the Grain v1 byte stream against vectors
// generated independently by testdata/gen_kat.py (Python `cryptography`). The
// Go implementation must reproduce the external bytes bit-for-bit; a passing
// self-round-trip alone would not catch a shared encrypt/decrypt mistake.
func TestFileFormatKnownAnswers(t *testing.T) {
	doc := loadKnownAnswerVectors(t)

	require.Equal(t, "grain-file-v1", doc.Format)
	require.Equal(t, FileMagic, doc.Magic)
	require.Equal(t, FileVersion, doc.Version)
	require.Equal(t, FileChunkSize, doc.ChunkSize)
	require.Equal(t, 16, doc.AEADOverhead)
	require.Equal(t, fileEncryptionInfo, doc.HKDFInfo)
	require.NotEmpty(t, doc.Vectors)

	ctx := context.Background()
	for _, v := range doc.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			masterKey := mustHex(t, v.MasterKeyHex)
			salt := mustHex(t, v.SaltHex)
			baseNonce := mustHex(t, v.BaseNonceHex)
			contextAAD := mustHex(t, v.ContextAADHex)
			plaintext := mustBase64(t, v.PlaintextB64)
			wantStream := mustBase64(t, v.StreamB64)
			wantKeyID := mustHex(t, v.KeyIDHex)

			if !v.KeyIDOverridden {
				assert.Equal(t, DeriveKeyID(masterKey), wantKeyID,
					"DeriveKeyID must match the independent implementation for derived IDs")
			}

			fe, err := NewAESFileEncryptor(masterKey)
			require.NoError(t, err)
			defer fe.Zero()

			// An overridden key ID (key-id-override vector) must be reproduced
			// via the public SetKeyID API.
			if !bytes.Equal(fe.KeyID(), wantKeyID) {
				require.NoError(t, fe.SetKeyID(wantKeyID))
				assert.Equal(t, wantKeyID, fe.KeyID())
			}

			// Deterministic header: salt then base nonce.
			random := bytes.NewReader(append(append([]byte(nil), salt...), baseNonce...))
			var got bytes.Buffer
			require.NoError(t, fe.encryptStream(ctx, bytes.NewReader(plaintext), &got, contextAAD, random))
			require.True(t, bytes.Equal(wantStream, got.Bytes()),
				"stream bytes must match testdata/gen_kat.py (see FORMAT.md)")

			var out bytes.Buffer
			require.NoError(t, fe.DecryptStreamWithAAD(ctx, bytes.NewReader(wantStream), &out, contextAAD))
			require.True(t, bytes.Equal(plaintext, out.Bytes()))

			if len(contextAAD) > 0 {
				out.Reset()
				err = fe.DecryptStreamWithAAD(ctx, bytes.NewReader(wantStream), &out, nil)
				require.ErrorIs(t, err, ErrInvalidCiphertext,
					"a context mismatch must fail authentication")
			}

			// Expected-key-ID routing: the matching ID decrypts, a different
			// 16-byte ID is rejected before any KDF/AEAD work.
			require.NoError(t, fe.SetExpectedKeyID(wantKeyID))
			out.Reset()
			require.NoError(t, fe.DecryptStreamWithAAD(ctx, bytes.NewReader(wantStream), &out, contextAAD))

			wrongKeyID := bytes.Repeat([]byte{0x5a}, FileKeyIDLen)
			if bytes.Equal(wrongKeyID, wantKeyID) {
				wrongKeyID[0] ^= 0xFF
			}
			require.NoError(t, fe.SetExpectedKeyID(wrongKeyID))
			err = fe.DecryptStreamWithAAD(ctx, bytes.NewReader(wantStream), &bytes.Buffer{}, contextAAD)
			require.ErrorIs(t, err, ErrKeyIDMismatch)

			// Walk the frame headers and confirm chunk boundaries.
			var lengths []int
			rest := wantStream[FileHeaderSize:]
			for len(rest) > 0 {
				require.GreaterOrEqual(t, len(rest), 5)
				isLast := rest[0]
				chunkLen := int(rest[1])<<24 | int(rest[2])<<16 | int(rest[3])<<8 | int(rest[4])
				if len(v.ChunkLengths) > len(lengths) {
					// The frame stores the ciphertext length (plaintext + 16-byte tag).
					require.Equal(t, v.ChunkLengths[len(lengths)]+16, chunkLen,
						"frame length must equal chunk plaintext length plus AEAD overhead")
				}
				lengths = append(lengths, chunkLen)
				rest = rest[5+chunkLen:]
				if isLast == 1 {
					require.Empty(t, rest, "final frame must end the stream")
				}
			}
			assert.Len(t, lengths, len(v.ChunkLengths))
		})
	}
}

// TestFileFormatKnownAnswersRejectsTampering uses the independent vectors as
// negative inputs: every header field and every frame must be authenticated.
func TestFileFormatKnownAnswersRejectsTampering(t *testing.T) {
	doc := loadKnownAnswerVectors(t)
	ctx := context.Background()

	for _, v := range doc.Vectors {
		if v.Name != "multi-chunk-context-aad" && v.Name != "short-nil-aad" {
			continue // one multi-chunk and one single-chunk vector is enough here
		}
		t.Run(v.Name, func(t *testing.T) {
			masterKey := mustHex(t, v.MasterKeyHex)
			contextAAD := mustHex(t, v.ContextAADHex)
			stream := mustBase64(t, v.StreamB64)

			decrypt := func(data []byte) error {
				fe, err := NewAESFileEncryptor(masterKey)
				require.NoError(t, err)
				defer fe.Zero()
				return fe.DecryptStreamWithAAD(ctx, bytes.NewReader(data), &bytes.Buffer{}, contextAAD)
			}

			clone := func() []byte { return append([]byte(nil), stream...) }

			payload := clone()
			payload[FileHeaderSize+5+2] ^= 0x01 // first byte of the first chunk payload
			require.ErrorIs(t, decrypt(payload), ErrInvalidCiphertext, "payload tamper")

			truncated := stream[:len(stream)-1]
			require.ErrorIs(t, decrypt(truncated), ErrInvalidCiphertext, "truncation")

			trailing := append(clone(), 0x00)
			require.ErrorIs(t, decrypt(trailing), ErrInvalidCiphertext, "trailing byte")

			magic := clone()
			magic[0] ^= 0xFF
			require.ErrorIs(t, decrypt(magic), ErrInvalidCiphertext, "magic")

			version := clone()
			version[4] = 0x02
			require.ErrorIs(t, decrypt(version), ErrUnsupportedFormat, "unknown version")

			flags := clone()
			flags[fileHeaderFlagsOffset] = 0x01
			require.ErrorIs(t, decrypt(flags), ErrInvalidCiphertext, "reserved flags")

			salt := clone()
			salt[fileHeaderSaltOffset] ^= 0xFF
			require.ErrorIs(t, decrypt(salt), ErrInvalidCiphertext, "salt")

			nonce := clone()
			nonce[fileHeaderNonceOffset] ^= 0xFF
			require.ErrorIs(t, decrypt(nonce), ErrInvalidCiphertext, "base nonce")

			keyID := clone()
			keyID[fileHeaderKeyIDOffset] ^= 0xFF
			require.ErrorIs(t, decrypt(keyID), ErrInvalidCiphertext, "key ID tamper")

			frameFlags := clone()
			frameFlags[FileHeaderSize] = 0x02
			require.ErrorIs(t, decrypt(frameFlags), ErrInvalidCiphertext, "invalid isLast")

			frameLen := clone()
			frameLen[FileHeaderSize+1] = 0xFF
			frameLen[FileHeaderSize+2] = 0xFF
			frameLen[FileHeaderSize+3] = 0xFF
			frameLen[FileHeaderSize+4] = 0xFF
			require.ErrorIs(t, decrypt(frameLen), ErrInvalidCiphertext, "frame length")

			// Expected key ID mismatch on an otherwise valid stream.
			fe, err := NewAESFileEncryptor(masterKey)
			require.NoError(t, err)
			defer fe.Zero()
			wrong := bytes.Repeat([]byte{0x33}, FileKeyIDLen)
			require.NoError(t, fe.SetExpectedKeyID(wrong))
			require.ErrorIs(t, fe.DecryptStreamWithAAD(ctx, bytes.NewReader(stream), &bytes.Buffer{}, contextAAD),
				ErrKeyIDMismatch, "expected key ID mismatch")
		})
	}
}
