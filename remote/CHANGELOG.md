# remote 变更记录

## Unreleased

### 新增

- 初始 `remote` 模块：SSH 凭据解析/连接/单命令执行，WinRM 客户端构造与端点展示。
- Windows 支持：私钥读取与 SSH agent 命名管道按平台拆分，Windows 目标可构建并运行测试。
- `SSHAuthConfig.OnDefaultKeyError`：默认密钥存在但无法读取时可观测。
- `SSHAuthConfig.OnPrivateKeyError`：`ContinueOnPrivateKeyError` 跳过显式私钥时仍可观察加载错误。
- `SSHAuthConfig.OnAgentError`：`SSH_AUTH_SOCK` 非空但 agent 连接失败时回调路径与错误，同时继续尝试其他凭据。
- `SSHAuthConfig.ContinueOnPrivateKeyError`：显式私钥加载失败时是否继续尝试其他凭据。
- `WinRMConfig.AllowInsecureHTTP`：非 TLS WinRM 的显式放行开关。
- `WinRMConfig.ClientCert`/`ClientKey` 在 `basic`/`ntlm`/`credssp` 的 HTTPS 传输中也会写入 `Endpoint.TLSConfig`，支持双向 TLS；`cert` 认证可省略 `User`。
- 导出 `remote.Registry`：应用启动时可替换，以自定义错误文案、HTTP 状态映射与堆栈采集。
- `WinRMClient`：`NewWinRMClient` 返回受控客户端，提供 `Run*` / `Run*Context` 方法与 `Close`；操作串行化，context 取消时关闭在途连接。

### 安全修复

- WinRM 默认拒绝非 TLS 连接，避免 Basic 凭据与命令内容明文传输。
- WinRM 在构造阶段校验 CA/客户端证书 PEM 与证书-私钥配对。
- 显式 SSH 私钥路径加载失败默认报错，不再静默回退。
- keyboard-interactive 只回答单轮非回显密码 prompt；多轮/回显 challenge 报错，避免密码泄漏到 OTP 等提示。
- SSH 握手期间监听 context，取消时关闭连接并返回标准 context 错误。
- SSH 地址支持省略端口（默认 22）并校验端口/主机格式；非法 WinRM 端口不再静默回退。
- `CaptureHostKey(nil)` 不再静默接受任意主机密钥，而是返回 `CodeConfigError`（fail-closed）。
- WinRM 主机校验拒绝 `?`、`#`、`@` 及非法主机名/IPv6 区域标识；设置客户端证书但未启用 TLS 时拒绝构造。
- SSH 端口校验拒绝 `+22`、`022`、空端口与越界端口，避免与拨号库解析不一致。
- SSH 主机校验只接受 ASCII 主机名或 IP，拒绝下划线、`?`/`#`/`@`/逗号、方括号主机名与非法 DNS label；`ParseHostKey` 只接受 `MarshalHostKey` 生成的单行规范格式，拒绝 options、注释与多行内容。

### 修复

- WinRM `negotiate` 不再静默降级为 NTLM，而是与 `kerberos` 一样返回 `CodeProtocolUnsupported`，避免调用方误以为启用了 Kerberos。
- `RunSSHCommand` 在 `client.NewSession()` 阶段也响应 context 取消；此前对端不响应 channel-open 时可能超过调用方超时仍阻塞。
- SSH 地址拒绝主机名中的空白字符（如 `host :22`），此前会通过校验并在拨号阶段才失败。
- WinRM 对方括号 IPv6（如 `[::1]`）返回针对性的配置错误，而不是误报“不要包含端口”。
- 移除 `ssh.ClientConfig.Timeout` 的无效赋值：`NewClientConn` 不读取该字段，握手超时由连接 deadline 控制（行为不变）。
- 修正 README 中“客户端证书能组成有效证书链”的表述：实际只校验证书与私钥可解析且匹配。
- `DialSSH` / `ProbeSSHHostKey` 的 `Timeout` 改为约束拨号与握手的同一绝对 deadline，总耗时不再可能接近两倍配置值。
- `DialSSH` 实际拨号使用裁剪空白后的用户名，不再把 `" root "` 原样发送给服务端。
- Windows SSH agent 打开命名管道受 context 与 5 秒拨号超时约束，超时或取消后晚到的连接会被关闭。
- `ResolveSSHAuth` 在入口与 SSH agent 拨号失败时检查 context，取消/超时返回标准 context 错误，不再被包装为 `CodeConfigError`。
- Windows SSH agent 命名管道改用 `FILE_FLAG_OVERLAPPED` 打开，修复 `ssh/agent` 并发读写在同步句柄上死锁、连接真实 Windows agent 时挂起的问题。
- `WinRMClient` 注入的拨号器恢复上游默认的 30 秒连接超时与 keepalive，避免替换 Dial 后丢失拨号超时。

### 兼容性说明

- `WinRMConfig.Transport` 为 `negotiate` 时不再按 NTLM 处理，而是返回 `CodeProtocolUnsupported`；如目标使用 NTLM，请显式设置 `ntlm`。该包尚未发布，不涉及线上迁移。
- `WinRMConfig` 新增 `AllowInsecureHTTP`，默认 `false`。此前默认可构造 HTTP 客户端；升级后需显式放行。
- `DialSSH` 的 `CodeMissingParam` 场景保留；WinRM 缺少主机/用户改为 `CodeMissingParam`，与 SSH 一致。
- `DialSSH` 未配置 `HostKeyCallback` 时在拨号前返回 `CodeConfigError`，仍保持 fail-closed。
- `RunSSHCommand` 创建 session 失败改为 `CodeSSHConnectionFailed`；`ParseHostKey` 格式错误改为 `CodeInvalidFormat`。
- `SSHAuthConfig` 新增 `OnPrivateKeyError`，为向后兼容的可选字段。
- `SSHAuthConfig` 新增 `OnAgentError`，为向后兼容的可选字段。
- `CaptureHostKey(nil)` 行为从“接受任意主机密钥”改为返回 `CodeConfigError`；有依赖该写法的测试需显式改用 `ssh.InsecureIgnoreHostKey()`。
- `WinRMConfig.ClientCert`/`ClientKey` 不再能用 `AllowInsecureHTTP` 搭配；必须启用 TLS。`Transport: "cert"` 时 `User` 改为可选。
- `remote/go.mod` 将 `errorx` 依赖升级到 `v0.5.0`，`fileutils` 直接依赖已发布的 `v0.1.0`；因 `errorx v0.5.0` 尚未打 tag 发布，开发期保留 `replace .../errorx => ../errorx`，发布前需移除并重新运行 `go mod tidy`。同时将 `golang.org/x/net` 升级到 `v0.64.0`。
- `NewWinRMClient` 返回类型由 `*winrm.Client` 改为 `*WinRMClient`，调用方改用包装器的 `Run*` / `Run*Context` 方法与 `Close`；模块尚未发布，不涉及线上迁移。
- SSH 主机与 `ParseHostKey` 的严格化可能拒绝此前可接受的非常规主机名或带注释/额外内容的主机密钥文本。
- WinRM CredSSP 依赖上游库的内层 TLS 配置，无法为仅支持 CBC 套件的旧系统（如 Windows Server 2012 R2）启用兼容套件；此类环境请使用 NTLM + TLS 或升级目标系统。

### 测试

- 覆盖率提升到 89%+，新增加密私钥、默认密钥、agent、上下文取消、WinRM TLS 校验/HTTP 守卫、错误码与交叉编译测试。
- 新增 session 创建阶段取消、Probe 取消、显式私钥错误回调、SSH 地址空白/方括号 IPv6 与 WinRM TLS 集成测试。
- 新增 `CaptureHostKey` fail-closed、SSH 握手超时、stdin 透传、用户名裁剪、agent 超时清理与 `OnAgentError`、WinRM 主机校验、cert 空用户名、双向 TLS 集成与 credssp 构造测试。
- 新增 `ResolveSSHAuth` 已取消 context 与 WinRM 主机首尾空白裁剪的回归测试。
- 新增 WinRM 主机严格校验、SSH 主机严格校验、`ParseHostKey` 拒绝非规范内容、`WinRMClient` 取消/复用/`Close`/串行化及全部 `Run*` 包装方法测试；在真实 Windows 11/Windows Server 2012 R2 虚拟机验证 WinRM NTLM 与 Win11 CredSSP、SSH 密码以及 Win11 SSH agent（含命名管道 overlapped I/O 修复）。Windows Server 2012 R2 的 CredSSP 因上游 TLS 套件限制未通过。
