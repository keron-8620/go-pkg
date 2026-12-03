# 迁移指南（pre-1.0 清理）

`cryptoutil` 首个正式版本为 `v0.1.0`。本文件记录模块在 1.0 之前（含 v0.1.0 相对于早期
开发快照）的破坏性调整，
供已经固定到某个 commit 的使用者升级时参考。v0.1.0 之前没有旧的正式 release，也不保留
向后兼容层：升级时请按下面的对照表直接改调用点。

## 文件格式：只保留 v1

- 旧版本曾写入 V1、V2、V3 三种流格式，并通过 `SetVersion` 切换。
- 现在只有 `FileVersion = 0x01` 一种格式，50 字节头（magic、版本、flags、16 字节
  key ID、16 字节 HKDF salt、12 字节 base nonce），完整头参与每块 AAD。
  字节级定义与已知答案向量见 [FORMAT.md](FORMAT.md)。
- `SetVersion`、`FileVersionV1/V2/V3`、`BlockProvider` 构造、`NewFileEncryptor`
  别名均被移除。
- 用旧代码写出的密文无法被当前版本解密。如果已有数据：先用旧 commit 解密，
  再用当前版本重新加密；新数据直接使用 v1。

## API 对照

| 旧 API | 新 API | 说明 |
| --- | --- | --- |
| `NewFileEncryptor(key)` | `NewAESFileEncryptor(key)` | 只接受 `[]byte` key |
| `NewFileEncryptor(gcmCipher)` / `BlockProvider` | 不再支持 | 只接受主密钥，内部派生 AEAD |
| `enc.SetVersion(v)` | 不再支持 | 单版本 v1 |
| `GenerateRandomString(n)` | `GenerateRandomBase64(n)` | 返回 `n` 个随机字节的 URL-safe base64（无 padding） |
| `Sign(..., opts...)` / `VerifySignature(..., opts...)` | `Sign(..., opts *RSASignatureOptions)` | 不再静默忽略第二个及以后 options |
| `EncryptOAEPString(..., label...)` | `EncryptOAEPString(..., label []byte)` | 单值而非变参 |
| `PublicFromPrivate` | `PublicKey` / `ExtractPublicKey` | 别名移除 |
| `HMACHasher.HashString` / `VerifyString` | `HashHex`/`HashBase64` + `VerifyHex`/`VerifyBase64` | 原始哈希统一用显式编码 |
| `SHA256Hasher.HashString` / `VerifyString` | 同上 | |
| `SHA512Hasher.HashString` / `VerifyString` | 同上 | |
| 包级 `VerifyString` | `VerifyStringAuto` | 弃用别名移除 |

password hasher（Argon2id/scrypt/bcrypt）的 `HashString`/`VerifyString` **保留**，
它们处理 PHC/bcrypt 字符串。

## 错误语义

- 所有可预期失败现在都包装哨兵错误，`errors.Is` 在全部入口一致可用：
  `ErrInvalidKey`、`ErrInvalidKeySize`、`ErrInvalidParameter`、
  `ErrUnsupportedAlgorithm`、`ErrEmptyKey`、`ErrInvalidHashFormat`、
  `ErrInvalidCiphertext`、`ErrUnsupportedFormat`、`ErrKeyIDMismatch`、
  `ErrNotRegularFile`、`ErrDirSyncAfterRename`。
- 空密钥由 `ErrInvalidKeySize` 改为 `ErrEmptyKey`；未知算法由
  `ErrInvalidKeySize` 改为 `ErrUnsupportedAlgorithm`。
- 未知文件版本返回 `ErrUnsupportedFormat`；头部/key ID/密文认证失败返回
  `ErrInvalidCiphertext` 或 `ErrKeyIDMismatch`。

## 文件格式兼容与密钥轮换

- 格式不再变化时数据可直接迁移；需要与外部系统互通时，按
  [FORMAT.md](FORMAT.md) 实现解码器，字节级行为由
  `testdata/fileformat_kat.json` 固定。
- 主密钥轮换需要重新加密数据。v1 头部的 key ID 是公开路由标记：
  解密方可用 `SetExpectedKeyID` 在 KDF 之前拒绝不属于该密钥的密文，
  也可以按 key ID 选择正确的 KMS 主密钥。
- 调用方上下文（路径、记录 ID、版本号）通过 `*WithAAD` API 认证；
  上下文不写入密文，解密必须提供完全相同的字节。
