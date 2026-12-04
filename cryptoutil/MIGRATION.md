# 迁移指南（pre-1.0 清理）

`cryptoutil` 首个正式版本为 `v0.1.0`。本文件记录模块在 1.0 之前（含 v0.1.0 相对于早期
开发快照）的破坏性调整，
供已经固定到某个 commit 的使用者升级时参考。v0.1.0 之前没有旧的正式 release，也不保留
向后兼容层：升级时请按下面的对照表直接改调用点。

## v0.2.0 API 调整（破坏性）

v0.2.0 是一次安全加固重构，不保留旧行为。升级时需调整：

| 旧 API | 新 API | 说明 |
| --- | --- | --- |
| `NewBcryptHasher(cost) *BcryptHasher` | `(*BcryptHasher, error)` | 构造时校验 cost 范围（`bcrypt.MinCost`..`MaxBcryptCost`），不再延迟到 `Hash` 报错 |
| `NewBcryptHasherWithLegacyTruncation(cost) *BcryptHasher` | `(*BcryptHasher, error)` | 同上；旧数据验证仍可用，但必须显式处理错误 |
| `VerifySignature(..., nil)` 接受 PSS→PKCS#1 v1.5 双 scheme | 仅接受 PSS（自动盐长） | 验证 PKCS#1 v1.5 必须传 `&RSASignatureOptions{Scheme: RSASchemePKCS1v15}`；`VerifyMessageSignature` / `VerifyStringSignature` 同理 |
| `DeriveKeyFromBytes(password, salt)` 接受任意非空 salt | salt 长度必须为 `[8, 1024]` | scrypt 与 Argon2id 路径现在一致；短/超长 salt 返回 `ErrInvalidParameter` |
| `(*AESGCMCipher).Block()`、`(*XChaCha20Poly1305Cipher).AEAD()` | `UnsafeBlock()`、`UnsafeAEAD()` | 两者都直接交出原始原语：可自建 AEAD 用任意 nonce 加密，绕过 GCM 的 2^32 预算或直接复用 nonce。仅用于互操作/测试，常规路径请用 `EncryptWithAAD`/`DecryptWithAAD` |

新增哨兵 `ErrTooManyChunks`：解密流超过 `chunkLimit`（默认 2^32 帧）时返回，
避免对不可信输入做无界工作。加密路径的 `ErrNonceExhausted` 保持不变。

存量口令哈希注意：legacy 形式 `base64(salt||hash)` 现在与 PHC 一样要求摘要 ≥16 字节，
摘要更短的旧存量会返回 `ErrInvalidHashFormat`，需要重新哈希；该形式不携带盐长，
校验按 `ScryptHasher` 的 `saltLen`（默认 16）切分，用其他盐长写出的哈希无法验证，
请改用 PHC 格式或按 `NewScryptHasherWithParams` 传入匹配的 saltLen。

`EncryptStream` 在流中途出错时可能已向 `dst` 写出部分“已认证但未完成”的密文前缀；
需要原子落盘请用 `EncryptFile`。

## v0.1.1 API 调整

v0.1.1 修复了评估中发现的 API 不对称与边界问题，以下调用点需要调整：

| 旧 API | 新 API | 说明 |
| --- | --- | --- |
| `NewKeyManagerWithParams(...) *KeyManager` | `(*KeyManager, error)` | 构造时立即 `Validate`，非法参数不再延迟到派生时报错 |
| `km.Zero(key)` | `ZeroBytes(key)` | `KeyManager` 不持有密钥，方法移除，直接擦除切片 |
| `Sign(priv, hash, digest, &RSASignatureOptions{})` | 传 `nil` 或显式 `Scheme: "PSS"`/`"PKCS1v15"` | 非 nil options 在签名和验证两端都必须精确指定 scheme；nil 在签名与验证两端均使用 PSS（验证自动盐长），验证 PKCS#1 v1.5 必须显式指定 scheme |
| `PadRight`/`PadLeft` 按字节补齐 | 按 rune 计数补齐 | 与 `TruncateString` 一致；纯 ASCII 行为不变 |
| `GenerateRandomBytes`/`GenerateRandomBase64`/`GenerateRandomAlphanumeric` 无长度上限 | 上限 `MaxRandomBytes`（16 MiB） | 超出返回 `ErrInvalidParameter` |
| `HMACHasher{}.DigestSize()` 返回 32 | 返回 0 | 与零值 `Hash` 的报错行为对齐 |
| 含 `-----BEGIN` 的字符串一律按内联 PEM | 先按 PEM 解码；解码失败且不是现存文件时返回 `ErrInvalidParameter` | 包含该子串的普通文件路径仍可读；畸形内联内容不再报“文件不存在” |

行为变化（非签名变更）：

- `BcryptHasher.Hash`/`Verify` 对超过 72 字节的输入返回 `ErrInvalidParameter`，
  不再把输入交给 bcrypt 静默截断（`MaxBcryptPasswordLength`）。需要继续验证已按
  旧行为截断的存量哈希时，用 `NewBcryptHasherWithLegacyTruncation` 显式开启
  截断（仅验证旧数据；登录成功后用 `NewBcryptHasher` 重哈希）。
- `AESGCMCipher` 每实例强制 2^32 次加密预算，超限返回新增哨兵
  `ErrNonceExhausted`；该计数是实例级的，同一密钥只能对应一个实例，首次使用后
  不要复制该值，密钥轮换时应丢弃旧实例。
- `GenerateECDSAKeyPair` 与签名路径一样按曲线实现身份校验，自报标准名的包装曲线
  现在会被拒绝。

## v0.1.2 错误分类精度调整

v0.1.2 没有签名或文件格式变更，但收紧了若干错误分类（只影响依赖 `errors.Is` 的调用点）：

| 调用点 | 变化 |
| --- | --- |
| `DecryptStreamWithAAD`（header/payload 读取失败） | 只有 `io.EOF`/`io.ErrUnexpectedEOF` 截断带 `ErrInvalidCiphertext`；其它 I/O 错误不再带该哨兵，改为保留底层错误链（`errors.Is` 对原错误仍成立） |
| `DecryptOAEPString` 非法 Base64 | 现在带 `ErrInvalidCiphertext`（之前只有消息文本） |
| `DecryptOAEPWithHash`（本地 `*rsa.PrivateKey` 解密失败） | 现在带 `ErrInvalidCiphertext` |
| `DecryptOAEPWithHash`（`crypto.Decrypter`/KMS 后端失败） | 不带哨兵，保留后端错误链（可能是瞬时错误） |
| `VerifyStringSignature` 非法 Base64 | 现在带 `ErrInvalidParameter` |

若之前用 `errors.Is(err, ErrInvalidCiphertext)` 同时判断"流损坏"和"读取失败"，
需要把读取失败分支改为检查底层错误（如 `net.Error`、`io.ErrClosedPipe`）。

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
  `ErrInvalidCiphertext`、`ErrNonceExhausted`、`ErrUnsupportedFormat`、
  `ErrKeyIDMismatch`、`ErrNotRegularFile`、`ErrDirSyncAfterRename`。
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
