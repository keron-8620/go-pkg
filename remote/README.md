# remote

`remote` 是 `go-pkg` 的 SSH / WinRM 传输层模块，只负责凭据解析、连接、单条命令执行与 WinRM 客户端构造。命令编排、脚本上传、工作目录等业务语义由调用方负责。

要求 Go 1.27.4 及以上。

## 安装

模块路径为 `github.com/keron-8620/go-pkg/remote`。当前尚未发布 tag；在调用方模块中开发时使用 `replace`：

```go
require github.com/keron-8620/go-pkg/remote v0.0.0

replace github.com/keron-8620/go-pkg/remote => /path/to/go-pkg/remote
```

`remote/go.mod` 直接依赖 `errorx v0.5.0` 与 `fileutils v0.1.0`；`errorx v0.5.0` 尚未打 tag 发布，开发期通过 `replace` 指向本地 `../errorx`，发布前需移除该 `replace` 并重新运行 `go mod tidy`。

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
- `MarshalHostKey` 生成 `authorized_keys` 风格的单行主机公钥；`ParseHostKey` 只接受该规范形式（忽略首尾空白），拒绝 options、注释、多行或附加内容，错误码为 `CodeInvalidFormat`。
- `HostKeyCallback` 为 nil 时**拒绝连接**，不会静默接受任意主机密钥。首次纳管应显式使用 `CaptureHostKey(&captured)` 做 TOFU，之后必须用 `ssh.FixedHostKey` 校验；`CaptureHostKey(nil)` 会返回 `CodeConfigError` 而失败关闭，测试中需要无条件接受时请显式使用 `ssh.InsecureIgnoreHostKey()`。
- `SSHConfig.Timeout` 约束 TCP 拨号与 SSH 握手的总时长（先拨号再握手不会重新计时）；若 context 的 deadline 更早，以更早者为准。`DialSSH` / `ProbeSSHHostKey` 在拨号与握手期间都监听 context；取消时关闭底层连接并返回 `context.Canceled` / `context.DeadlineExceeded`。
- `RunSSHCommand` 在创建 session 与执行命令期间都监听 context；取消时会关闭 session 与底层 client，因此该 client 之后不可复用。不要将同一个 client 在可能取消的并发调用间共享：一次取消会关闭 client 并中断使用它的其他 session，并发任务请使用独立连接。`RunSSHCommandCombined` 用互斥 writer 合并 stdout/stderr；命令本身的失败（如非零退出）原样返回，可用 `errors.As` 提取 `*ssh.ExitError`。
- `ResolveSSHAuth` 的密码会同时启用 password 与单轮 keyboard-interactive；多轮/回显 challenge 直接报错，避免把密码发给 OTP 等问题。该函数在入口与 SSH agent 拨号期间检查 context，取消或超时时返回 `context.Canceled` / `context.DeadlineExceeded`，不会包装为配置错误。
- 显式 `PrivateKeyPath` 加载失败默认直接报错（防止路径拼写错误被忽略）；需要继续尝试密码/agent 时设置 `ContinueOnPrivateKeyError: true`，并通过 `OnPrivateKeyError` 观察被跳过的加载错误。
- `EnableDefaultKeys` 会尝试 `~/.ssh/id_ed25519`、`id_ecdsa`、`id_rsa`；不存在时静默跳过，存在但不可读时可通过 `OnDefaultKeyError` 观察。Unix 上使用 `fileutils.ReadPrivateKeyFile`，会拒绝符号链接、非普通文件、非当前用户所有、组/其他可读写的私钥与超过 1 MiB 的文件。
- `EnableAgent` 在 `SSH_AUTH_SOCK` 非空但 agent 连接失败时会继续尝试其他凭据，并通过 `OnAgentError` 回调暴露路径与错误；`SSH_AUTH_SOCK` 为空时不回调。Windows 命名管道以 overlapped I/O 打开以支持 `ssh/agent` 并发读写；打开本身不可取消，等待受 `context` 与 5 秒 agent 拨号超时约束，超时后晚到的连接会被关闭。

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
if err != nil {
	return err
}
defer func() { _ = client.Close() }()
```

- 未启用 TLS 时默认拒绝构造客户端：HTTP 下 Basic 凭据可逆、命令内容明文。确认在可信网络使用时必须显式设置 `AllowInsecureHTTP: true`。
- `Host` 首尾空白会被去除，其余只接受合法的 ASCII 主机名或 IP：不接受 `http://`、路径、内部空白、`?`/`#`/`@`、方括号或 `host:port`；IPv6 直接写 `::1`，不要加方括号或 `%zone`；端口使用 `Port`。主机名允许单个结尾点，单个 label 不超过 63 字符，总长度不超过 253。
- `Port` 为 0 时按 `UseTLS` 选择 5985/5986；非 0 越界返回 `CodeConfigError`。
- `Transport` 支持 `basic`、`plaintext`、`ntlm`、`cert`、`credssp`；`negotiate`、`kerberos` 与未知值返回 `CodeProtocolUnsupported`（本包不实现 Kerberos；需要 NTLM 时请显式使用 `ntlm`）。
- `User` 除 `cert` 认证外均为必填；`Transport: "cert"` 使用客户端证书认证，可省略 `User`（由 Windows 证书映射确定账户）。
- `CACert` 必须是有效 PEM；`ClientCert`/`ClientKey` 必须成对且证书与私钥匹配（`tls.X509KeyPair` 可解析），否则在构造阶段返回 `CodeConfigError`。设置客户端证书时必须启用 TLS（`UseTLS: true` 或 `Transport: "cert"`），否则返回 `CodeConfigError`。
- `cert` 认证强制 TLS；`basic`/`ntlm`/`credssp` 在 TLS 下也会把 `ClientCert`/`ClientKey` 写入 `Endpoint.TLSConfig` 以支持双向 TLS。
- `NewWinRMClient` 返回的 `*WinRMClient` 会串行化操作：同一客户端同一时间只应执行一个命令，使用完毕后调用 `Close` 释放连接。`RunWithContext`、`RunCmdWithContext`、`RunPSWithContext` 与 `RunWithContextWithInput` 在 context 取消或超时时会关闭由本包 Dial 建立的连接并返回标准 context 错误；取消后仍可继续使用该客户端（后续调用会重新建立连接）。
- `Timeout` 只约束 WinRM HTTP 响应头等待（透传为 `Endpoint.Timeout`，默认 90 秒）；TCP 拨号使用 30 秒默认超时并受调用 context 约束。底层 `masterzen/winrm` 的 `Post` 内部仍使用 `context.Background()`，本包通过关闭在途网络连接来中断等待。CredSSP 握手使用上游库的内存连接，若服务端返回空的 `WWW-Authenticate: CredSSP` 导致握手卡住，关闭网络连接可能无法解除该等待。
- CredSSP 需要目标系统的 TLS 1.2 密码套件与 Go 默认套件有交集。上游 `masterzen/winrm` 的 CredSSP 内层 TLS 固定 TLS 1.2 且不暴露 `CipherSuites`；Go 1.27 默认套件不包含 CBC，而 Windows Server 2012 R2 等旧系统仅支持 CBC，因此这类系统上的 CredSSP 握手会失败。此类环境请升级目标系统，或改用 `Transport: "ntlm"` 并启用 TLS（`UseTLS: true`）。

## 平台支持

- Linux、macOS、类 BSD 等 Unix 平台：完整支持；私钥读取使用 `fileutils` 的严格权限校验。
- Windows：可编译并运行 SSH/WinRM（CI 覆盖 windows/amd64 构建与测试）。私钥读取为尽力而为的安全检查（拒绝符号链接、非普通文件、超过 1 MiB 的文件，并校验打开前后为同一文件），但 Windows 没有可移植的 Unix 权限位，因此不校验 ACL/属主。SSH agent 通过 `\\.\pipe\openssh-ssh-agent` 命名管道连接，等待受 context 与 5 秒拨号超时约束。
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

集成测试使用进程内 SSH 服务器与假 WS-Man HTTP/HTTPS（含双向 TLS）服务器，不依赖真实主机。Windows 目标：

```bash
GOOS=windows GOARCH=amd64 GOWORK=off go build ./...
GOOS=windows GOARCH=amd64 GOWORK=off go test -c -o /tmp/remote.test.exe .
```

变更记录见 [CHANGELOG.md](CHANGELOG.md)。
