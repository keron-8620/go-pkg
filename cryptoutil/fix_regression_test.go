package cryptoutil

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 截断 PHC 哈希段会按攻击者指定的长度派生摘要，1 字节摘要下错误口令也
// 可能碰撞成功。验证端必须拒绝过短的摘要，而不是拿它做 ConstantTimeCompare。
func TestPHCVerificationRejectsTruncatedDigest(t *testing.T) {
	argon := NewArgon2idHasher()
	argonHash, err := argon.HashString("correct horse battery staple")
	require.NoError(t, err)
	scryptHasher := NewScryptHasher()
	scryptHash, err := scryptHasher.HashString("correct horse battery staple")
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		hash   string
		verify func(string, string) (bool, error)
	}{
		{"argon2id", argonHash, argon.VerifyString},
		{"scrypt", scryptHash, scryptHasher.VerifyString},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := strings.Split(tc.hash, "$")
			require.NotEmpty(t, parts)
			parts[len(parts)-1] = base64.RawStdEncoding.EncodeToString([]byte{0x00})
			truncated := strings.Join(parts, "$")

			ok, err := tc.verify("wrong password", truncated)
			require.False(t, ok, "a 1-byte digest must never authenticate a wrong password")
			require.ErrorIs(t, err, ErrInvalidHashFormat)
		})
	}
}

// legacy scrypt 的 base64(salt||hash) 形式与 PHC 路径同属一个绕过类别：
// scrypt.Key 被要求派生出 len(expectedHash) 字节，1 字节摘要下错误口令有
// 约 1/256 概率被接受，因此 legacy 路径也必须拒绝过短摘要。
func TestLegacyScryptVerificationRejectsTruncatedDigest(t *testing.T) {
	hasher := NewScryptHasher()

	truncated := base64.StdEncoding.EncodeToString(append(make([]byte, hasher.saltLen), 0x00))
	ok, err := hasher.VerifyString("wrong password", truncated)
	require.False(t, ok, "a 1-byte legacy digest must never authenticate a wrong password")
	require.ErrorIs(t, err, ErrInvalidHashFormat)

	// A full-length digest is still a well-formed legacy hash: no error, just no match.
	full := base64.StdEncoding.EncodeToString(append(make([]byte, hasher.saltLen), make([]byte, 32)...))
	ok, err = hasher.VerifyString("wrong password", full)
	require.False(t, ok)
	require.NoError(t, err)
}

func TestGenerateRandomKeyWithSizeBounds(t *testing.T) {
	_, err := GenerateRandomKeyWithSize(minDerivedKeyLen - 1)
	require.ErrorIs(t, err, ErrInvalidKeySize)
	_, err = GenerateRandomKeyWithSize(maxDerivedKeyLen + 1)
	require.ErrorIs(t, err, ErrInvalidKeySize)

	key, err := GenerateRandomKeyWithSize(minDerivedKeyLen)
	require.NoError(t, err)
	require.Len(t, key, minDerivedKeyLen)
}

// 流式入口对 nil 读写方应返回 ErrInvalidParameter（与库内其他入口一致），
// 而不是在 io.ReadFull / Write 处 panic。
func TestStreamEntryPointsRejectNilInputs(t *testing.T) {
	enc, err := NewAESFileEncryptor(make([]byte, 32))
	require.NoError(t, err)
	defer enc.Zero()

	var sb strings.Builder
	src := strings.NewReader("payload")

	require.ErrorIs(t, enc.EncryptStream(context.Background(), nil, &sb), ErrInvalidParameter)
	require.ErrorIs(t, enc.EncryptStream(context.Background(), src, nil), ErrInvalidParameter)
	require.ErrorIs(t, enc.DecryptStream(context.Background(), nil, &sb), ErrInvalidParameter)
	require.ErrorIs(t, enc.DecryptStream(context.Background(), src, nil), ErrInvalidParameter)
}
