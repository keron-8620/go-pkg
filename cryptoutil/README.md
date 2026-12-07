# cryptoutil

`cryptoutil` 提供 Go 项目常用的密码学原语、流式文件加解密与安全辅助函数：

- AEAD 对称加密：AES-GCM（128/192/256 位密钥）、XChaCha20-Poly1305（`NewAESGCMCipher`、`NewXChaCha20Poly1305Cipher`）。
- 流式文件/数据加密：`AESFileEncryptor`（64 KiB 分块 + STREAM 构造、原子替换、POSIX 上 0600 权限）。
- 口令哈希：Argon2id、scrypt、bcrypt（PHC 格式 + 常量时间比较）。
- 密钥派生：HKDF（SHA-2 家族；拒绝 MD5/SHA-1）、`KeyManager`（scrypt/Argon2id）。
- 消息认证：HMAC-SHA256 / HMAC-SHA512、SHA-256 / SHA-512。
- 非对称：RSA（生成与校验均强制 2048–16384 位；OAEP/PSS/PKCS#1 v1.5）、ECDSA P-256/384/521、Ed25519 的生成、加解密、签名与 PEM 编解码。
- 随机数/随机密码/密钥生成，PEM/DER 解析，敏感内存擦除（`ZeroBytes`）。

English version: [README.en.md](README.en.md).

## 安装

本仓库是多模块仓库，模块路径为 `github.com/keron-8620/go-pkg/cryptoutil`。多模块仓库中的
子模块必须使用带模块前缀的 tag（形如 `cryptoutil/vX.Y.Z`）才能被 `go get` 解析。
线上最新标签为 `cryptoutil/v0.1.2`（首版为 `cryptoutil/v0.1.0`）；`main` 上已合入
0.2.0 的安全加固重构（破坏性变更见 [CHANGELOG.md](CHANGELOG.md) 与
[MIGRATION.md](MIGRATION.md)），`cryptoutil/v0.2.0` 打标签后请改用 `@v0.2.0`：

```bash
go get github.com/keron-8620/go-pkg/cryptoutil@v0.1.2   # 0.2.0 打标签前
go get github.com/keron-8620/go-pkg/cryptoutil@v0.2.0   # 0.2.0 打标签后
```

也可以固定到某个 commit（伪版本）以保证可复现。最低 Go 版本为 `go 1.26.0`，该下限来自
`golang.org/x/crypto v0.59.0` 自身的 `go.mod`。

## 快速开始

```go
import "github.com/keron-8620/go-pkg/cryptoutil"

key, err := cryptoutil.GenerateRandomKeyWithSize(32) // 32 字节随机密钥
if err != nil {
	return err
}

// 1) AEAD
aeadCipher, err := cryptoutil.NewAESGCMCipher(key)
if err != nil {
	return err
}
sealed, err := aeadCipher.Encrypt([]byte("secret"))
if err != nil {
	return err
}
plain, err := aeadCipher.Decrypt(sealed)

// 2) 文件流式加解密（原子写入，失败不留半成品）
encryptor, err := cryptoutil.NewAESFileEncryptor(key)
if err != nil {
	return err
}
if err := encryptor.EncryptFile(ctx, "plain.bin", "cipher.bin"); err != nil {
	return err
}
if err := encryptor.DecryptFile(ctx, "cipher.bin", "plain.out"); err != nil {
	return err
}

// 3) 口令哈希
hasher := cryptoutil.NewArgon2idHasher()
stored, err := hasher.HashString("correct horse battery staple")
ok, err := hasher.VerifyString("correct horse battery staple", stored)

// 4) HMAC 校验
mac, err := cryptoutil.NewHMACHasher(key[:32], cryptoutil.HMACSHA256)
digest, err := mac.Hash([]byte("message"))
ok, err = cryptoutil.VerifyStringAuto(mac, "message", "hex-or-base64-digest")
```

## 错误分类

所有可预期的失败都包装了哨兵错误，可直接用 `errors.Is` 判断，同时保留原始错误信息：

```go
_, err := cryptoutil.NewAESGCMCipher(make([]byte, 15))
if errors.Is(err, cryptoutil.ErrInvalidKeySize) {
	// 密钥长度不合法
}

_, err = encryptor.EncryptFile(ctx, "/path/to/dir", "/tmp/out.enc")
if errors.Is(err, cryptoutil.ErrNotRegularFile) {
	// 源不是普通文件（目录 / FIFO / 设备）
}
```

可用哨兵：`ErrInvalidKey`、`ErrInvalidKeySize`、`ErrInvalidParameter`、
`ErrUnsupportedAlgorithm`、`ErrEmptyKey`、`ErrInvalidHashFormat`、
`ErrInvalidCiphertext`、`ErrNonceExhausted`、`ErrTooManyChunks`、`ErrUnsupportedFormat`、
`ErrKeyIDMismatch`、`ErrNotRegularFile`、`ErrDirSyncAfterRename`。

## 流式文件格式

格式定义、字节布局与已知答案向量（KAT）见 [FORMAT.md](FORMAT.md)。要点：

- 单一版本 `FileVersion = 0x01`，50 字节头：magic `GRNC` + 版本 + flags + 16 字节
  key ID + 16 字节 HKDF salt + 12 字节 base nonce。整个头作为每块 AAD 的前缀。
- 子密钥由 `HKDF-SHA256(master, salt, "grain-file-encryption-v1")` 派生；key ID 由
  `SHA-256("grain-file-key-id-v1" || 0x00 || master)` 截断 16 字节得到，用于在解密前
  路由/拒绝错误的主密钥。不传 `SetKeyID` 时自动取派生值。
- 分块 64 KiB，nonce 由 base nonce 与块序号异或得到；每块 AAD 携带头、块序号与
  “是否终止块”标志，因此块重排、插入、块级重放、截断都会被拒绝。整文件替换/回滚
  在单一主密钥下无法只靠格式区分，需要用 `*WithAAD` 绑定路径、记录 ID 或版本。
- 帧结构为 `isLast(1) + chunkLen(4) + ciphertext`，`chunkLen` 是密文长度（含 16 字节
  GCM tag）；非终止帧必须恰好是 64 KiB 明文对应的密文长度。
- `DecryptStream` 的尾部多余字节、缺失终止块、帧头/帧体损坏均返回
  `ErrInvalidCiphertext`；`DecryptFile` 失败时不会在目标路径留下文件。
- `EncryptFile` / `DecryptFile` 要求源是普通文件（符号链接可跟随），拒绝 FIFO
  与设备，避免 `os.Open` 阻塞。
- 可选上下文绑定：`EncryptStreamWithAAD` / `DecryptStreamWithAAD`（以及文件级
  `EncryptFileWithAAD` / `DecryptFileWithAAD`）把调用方提供的路径、记录 ID 等上下文
  一并认证。上下文不写入密文，解密必须提供完全相同的字节，否则首个分块即失败；
  用于防止同一主密钥下的整文件替换与回滚。
- 主密钥轮换需要重新加密数据；key ID 让旧/新密钥并存的解密路由可以用
  `SetExpectedKeyID` 明确拒绝不匹配的密文。

## API 选择指南

导出 API 覆盖了“包级便捷函数 + 类型化对象”两套入口；生产代码优先使用类型化对象，
以便复用连接/密钥、限制参数并统一错误处理：

| 场景 | 推荐入口 | 说明 |
| --- | --- | --- |
| 口令哈希 | `Argon2idHasher` / `ScryptHasher` / `BcryptHasher` | 参数在构造时校验；`Verify` 保留 `[]byte` |
| 消息认证 | `HMACHasher` | 并发安全、可 `Zero`、有 `DigestSize` |
| 文件加密 | `NewAESFileEncryptor` + `EncryptFile`/`DecryptFile` | 单版本 v1 格式，见 [FORMAT.md](FORMAT.md)；`EncryptStream` 用于流式场景 |
| 上下文绑定 | `EncryptStreamWithAAD` / `EncryptFileWithAAD` | 额外认证路径/记录 ID；解密端必须提供相同上下文 |
| 密钥派生 | `KeyManager` | 统一 scrypt/Argon2id 参数与 DoS 上限；构造时校验（saltLen 8–1024、N≤2^20、r/p≤16、128·N·r≤128 MiB） |
| 哈希/编码 | `h.HashHex` / `h.HashBase64` / `HashStringAuto` | 显式编码优先，避免隐式约定 |
| 非对称 | `Generate*KeyPair` + `Sign*`/`Verify*` + PEM 函数 | 签名哈希受 `ValidateSignatureHash` 约束 |

包级 `GenerateHMAC`/`VerifyHMAC`、`DeriveKeyArgon2id` 等是便捷包装，适合一次性调用；
需要控制生命周期或并发复用时选择对应类型。完整迁移说明见 [MIGRATION.md](MIGRATION.md)。

## 安全说明

- 口令/密钥请使用 `[]byte` 并在用完后调用 `ZeroBytes`；Go 的 `string` 不可擦除。
  `ZeroBytes` 是 best-effort：它只清除传入的切片，无法覆盖 `string` 转换副本、
  运行时数据或已展开的 AES 轮密钥。
- bcrypt 只接受 `[bcrypt.MinCost, MaxBcryptCost]`（=14）范围内的 cost；
  `NewBcryptHasher` / `NewBcryptHasherWithLegacyTruncation` 在构造时校验并返回
  `ErrInvalidParameter`；验证时若哈希中的 cost 超过上限也会直接返回
  `ErrInvalidParameter`，避免 cost=31 的哈希造成 CPU 拒绝服务。需要验证 cost 15–31
  的存量库时，用
  `NewBcryptHasherWithMaxCost` 显式放宽验证上限并尽快重新哈希，默认上限保持 14。
  bcrypt 只消费前 72 字节，`Hash`/`Verify` 对更长输入返回 `ErrInvalidParameter`
  而不是静默截断（`MaxBcryptPasswordLength`）。存量库若已包含被截断口令的哈希，
  可用 `NewBcryptHasherWithLegacyTruncation` 显式启用截断兼容（仅用于验证旧数据，
  登录成功后用 `NewBcryptHasher` 重哈希）。
- 签名哈希使用 `ValidateSignatureHash`：拒绝 MD5 / SHA-1 / RIPEMD-160，仅接受
  SHA-224 及以上的 SHA-2 家族（与 OAEP 的哈希策略一致）。ECDSA 仅接受
  P-256/P-384/P-521（生成器也按实现身份校验，自报标准曲线名的包装类型会被拒绝）；
  `Sign`/`VerifySignature` 要求 digest 长度等于所选哈希长度，底层 `SignECDSA`/
  `VerifyECDSA` 没有 hash 参数，按 FIPS 186-4 允许任意非空 digest 并截断。
  `RSASignatureOptions` 传 `nil` 时签名与验证均使用 PSS：签名盐长等于哈希长度
  （`DefaultRSASaltLength`），验证自动识别盐长；传入 `rsa.PSSOptions` 时其 `Hash`
  必须为 0 或与声明的哈希一致，否则返回 `ErrInvalidParameter`。
  验证 PKCS#1 v1.5 必须显式传 `Scheme: "PKCS1v15"`。显式传入时 `Scheme` 必须
  精确为 `"PSS"` 或 `"PKCS1v15"`，空值或拼写错误在签名和验证两端都会被拒绝。
- 哈希字符串编码约定：`HashHex` / `HashBase64` 显式指定编码；`HashStringAuto`
  对 password hasher 返回 PHC/bcrypt 字符串、其余返回 base64。password hasher 的
  `HashString`/`VerifyString` 处理 PHC/bcrypt 字符串；HMAC/SHA 等原始哈希不再提供
  `HashString`/`VerifyString`，请使用 `HashHex`/`HashBase64` 与
  `VerifyHex`/`VerifyBase64`（或 `VerifyStringAuto`）。
- PHC 解析是严格的：scrypt/Argon2id 拒绝重复、未知或缺失的参数（argon2 六段形式
  必须以 `v=` 开头）。流式写入遇到短写（`n < len(p)` 且无错误）返回
  `io.ErrShortWrite`；`EncryptStream` 返回时会擦除内部明文缓冲区。
- 96 位随机 nonce 的 AES-GCM 在大约 2^32 次加密后需要轮换密钥，或使用
  XChaCha20-Poly1305 的 192 位 nonce。`AESGCMCipher` 会强制该预算：同一实例
  超过 `MaxGCMEncryptionsPerKey` 次加密后返回 `ErrNonceExhausted`；该计数是
  实例级的，同一密钥只能对应一个实例，首次使用后不要复制该值，轮换后应丢弃
  旧实例。
- 加密文件的临时文件在 POSIX 上用 `Chmod(0600)` 收紧；Windows 的 `os.Chmod` 只能
  控制只读位，无法表达 0600，临时文件继承目标目录 ACL，请改为保护目录权限。
- 口令哈希/KDF 的外部互操作边界：bcrypt cost ≤14（可显式放宽）、密码 ≤72 字节；
  Argon2id 要求 `v=19` 且 m∈[1 MiB,256 MiB]、t∈[1,10]、p∈[1,16]；scrypt 要求
  N≤2^20、r≤16、p≤16 且 128·N·r≤128 MiB；PHC 解析拒绝重复/未知参数；外部 PHC 与 legacy `base64(salt||hash)` 形式都要求摘要 ≥16 字节。超出这些
  边界的外部哈希无法验证，这是有意的 DoS 防护。
- 加密的 PEM 私钥（RFC 1423 `Proc-Type: 4,ENCRYPTED` 或 PKCS#8
  `ENCRYPTED PRIVATE KEY`）会被 `ParsePrivateKeyPEM` 以 `ErrUnsupportedAlgorithm`
  拒绝；本包不接受口令，请先解密再加载。
- 文件格式的字节级正确性由 `testdata/gen_kat.py`（独立使用 Python `cryptography`）
  生成 `testdata/fileformat_kat.json`，再由 `TestFileFormatKnownAnswers` 逐字节比对；
  重新生成向量请运行 `python3 testdata/gen_kat.py`。
- 完整的支持范围与漏洞上报流程见 [SECURITY.md](SECURITY.md)。
- 变更记录见 [CHANGELOG.md](CHANGELOG.md)。
