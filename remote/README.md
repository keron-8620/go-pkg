# remote

`remote` 是 `go-pkg` 的 SSH / WinRM 传输层模块，只负责凭据解析、连接、单条命令执行与 WinRM 客户端构造。命令编排、脚本上传、工作目录等业务语义由调用方负责。

要求 Go 1.27.4 及以上。

## 安装

模块路径为 `github.com/keron-8620/go-pkg/remote`。当前尚未发布 tag；在仓库内开发时使用 `replace`：

```go
require github.com/keron-8620/go-pkg/remote v0.0.0

replace github.com/keron-8620/go-pkg/remote => /path/to/go-pkg/remote
```

发布前需先发布 `errorx v0.4.0` 与 `fileutils v0.1.0`，并移除 `remote/go.mod` 中的本地 `replace`。

## SSH

```go
import (
	"context"

	"golang.org/x/crypto/ssh"

	"github.com/keron-8620/go-pkg/remote"
)

auth, cleanup, err := remote.ResolveSSHAuth(ctx, remote.SSHAuthConfig{
	Password:          "secret",
	EnableAgent:       true,
	EnableDefaultKeys: true,
})
if err != nil {
	return err
}
defer cleanup()

client, err := remote.DialSSH(ctx, remote.SSHConfig{
	Addr:            "10.0.0.10", // 端口可省略，默认 22
	User:            "root",
	AuthMethods:     auth,
	HostKeyCallback: ssh.FixedHostKey(knownKey),
})
if err != nil {
	return err
}
defer client.Close()

out, err := remote.RunSSHCommandCombined(ctx, client, "whoami")
```

- `Addr` 支持 `host:port`、`host`（使用 `DefaultSSHPort`）与 `[::1]:22`；裸 IPv6 也可写成 `::1`。地址格式错误返回 `CodeInvalidFormat`。
- `HostKeyCallback` 为 nil 时**拒绝连接**，不会静默接受任意主机密钥。首次纳管应显式使用 `CaptureHostKey` 做 TOFU，之后必须用 `ssh.FixedHostKey` 校验。
- `DialSSH` / `ProbeSSHHostKey` 在 TCP 连接与 SSH 握手期间都监听 context；取消时关闭底层连接并返回 `context.Canceled` / `context.DeadlineExceeded`。
- `RunSSHCommand` 在创建 session 与执行命令期间都监听 context；取消时会关闭 session 与底层 client，因此该 client 之后不可复用；`RunSSHCommandCombined` 用互斥 writer 合并 stdout/stderr。命令本身的失败（如非零退出）原样返回，可用 `errors.As` 提取 `*ssh.ExitError`。
- `ResolveSSHAuth` 的密码会同时启用 password 与单轮 keyboard-interactive；多轮/回显 challenge 直接报错，避免把密码发给 OTP 等问题。
- 显式 `PrivateKeyPath` 加载失败默认直接报错（防止路径拼写错误被忽略）；需要继续尝试密码/agent 时设置 `ContinueOnPrivateKeyError: true`，并通过 `OnPrivateKeyError` 观察被跳过的加载错误。
- `EnableDefaultKeys` 会尝试 `~/.ssh/id_ed25519`、`id_ecdsa`、`id_rsa`；不存在时静默跳过，存在但不可读时可通过 `OnDefaultKeyError` 观察。Unix 上使用 `fileutils.ReadPrivateKeyFile`，会拒绝符号链接、非普通文件、非当前用户所有、组/其他可读写的私钥与超过 1 MiB 的文件。

## WinRM

```go
client, endpoint, err := remote.NewWinRMClient(remote.WinRMConfig{
	Host:      "10.0.0.20",
	Port:      5986,
	User:      "Administrator",
	Password:  "secret",
	UseTLS:    true,
	CACert:    caPEM,
	Transport: "ntlm",
})
```

- 未启用 TLS 时默认拒绝构造客户端：HTTP 下 Basic 凭据可逆、命令内容明文。确认在可信网络使用时必须显式设置 `AllowInsecureHTTP: true`。
- `Host` 只接受主机名或 IP，不接受 `http://`、路径或 `host:port`；IPv6 直接写 `::1`，不要加方括号；端口使用 `Port`。
- `Port` 为 0 时按 `UseTLS` 选择 5985/5986；非 0 越界返回 `CodeConfigError`。
- `Transport` 支持 `basic`、`plaintext`、`ntlm`、`cert`、`credssp`；`negotiate`、`kerberos` 与未知值返回 `CodeProtocolUnsupported`（本包不实现 Kerberos；需要 NTLM 时请显式使用 `ntlm`）。
- `CACert` 必须是有效 PEM；`ClientCert`/`ClientKey` 必须成对且证书与私钥匹配（`tls.X509KeyPair` 可解析），否则在构造阶段返回 `CodeConfigError`。
- `cert` 认证强制 TLS；使用客户端证书时请同时设置 `UseTLS: true`（或依赖 `cert` 的强制行为）。

## 平台支持

- Linux、macOS、类 BSD 等 Unix 平台：完整支持；私钥读取使用 `fileutils` 的严格权限校验。
- Windows：可编译并运行 SSH/WinRM（CI 覆盖 windows/amd64 构建与测试）。私钥读取为尽力而为的安全检查（拒绝符号链接、非普通文件、超过 1 MiB 的文件，并校验打开前后为同一文件），但 Windows 没有可移植的 Unix 权限位，因此不校验 ACL/属主。SSH agent 通过 `\\.\pipe\openssh-ssh-agent` 命名管道连接。
- plan9、js/wasm 等其他平台：可编译，但私钥读取与 SSH agent 返回不支持错误。

## 错误码

| 场景 | 错误码 |
| --- | --- |
| 缺少必填参数（地址、用户、认证方式等） | `errorx.CodeMissingParam` |
| 参数格式错误（SSH 地址/端口、主机密钥文本） | `errorx.CodeInvalidFormat` |
| nil client 等调用方编程错误 | `errorx.CodeInvalidParam` |
| 配置非法（主机密钥回调、WinRM 主机/端口/证书、HTTP 未显式放行） | `errorx.CodeConfigError` |
| SSH 连接、握手、会话创建失败 | `errorx.CodeSSHConnectionFailed` |
| WinRM 客户端创建失败 | `errorx.CodeWinRMConnectionFailed` |
| 不支持的 WinRM 认证方式 | `errorx.CodeProtocolUnsupported` |

context 取消/超时返回标准 `context.Canceled` / `context.DeadlineExceeded`，可用 `errors.Is` 判断。包级 `remote.Registry` 可在应用启动时替换，以自定义错误文案、HTTP 状态映射与堆栈采集；调用方仍用 `errorx.IsCode` 匹配。

## 测试

```bash
cd remote
GOWORK=off go test -race -count=1 ./...
GOWORK=off go test -count=1 -cover ./...
GOWORK=off go vet ./...
```

集成测试使用进程内 SSH 服务器与假 WS-Man HTTP 服务器，不依赖真实主机。Windows 目标：

```bash
GOOS=windows GOARCH=amd64 GOWORK=off go build ./...
GOOS=windows GOARCH=amd64 GOWORK=off go test -c -o /tmp/remote.test.exe .
```

变更记录见 [CHANGELOG.md](CHANGELOG.md)。
