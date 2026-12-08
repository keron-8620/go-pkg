# remote 变更记录

## Unreleased

### 新增

- 初始 `remote` 模块：SSH 凭据解析/连接/单命令执行，WinRM 客户端构造与端点展示。
- Windows 支持：私钥读取与 SSH agent 命名管道按平台拆分，Windows 目标可构建并运行测试。
- `SSHAuthConfig.OnDefaultKeyError`：默认密钥存在但无法读取时可观测。
- `SSHAuthConfig.OnPrivateKeyError`：`ContinueOnPrivateKeyError` 跳过显式私钥时仍可观察加载错误。
- `SSHAuthConfig.ContinueOnPrivateKeyError`：显式私钥加载失败时是否继续尝试其他凭据。
- `WinRMConfig.AllowInsecureHTTP`：非 TLS WinRM 的显式放行开关。
- 导出 `remote.Registry`：应用启动时可替换，以自定义错误文案、HTTP 状态映射与堆栈采集。

### 安全修复

- WinRM 默认拒绝非 TLS 连接，避免 Basic 凭据与命令内容明文传输。
- WinRM 在构造阶段校验 CA/客户端证书 PEM 与证书-私钥配对。
- 显式 SSH 私钥路径加载失败默认报错，不再静默回退。
- keyboard-interactive 只回答单轮非回显密码 prompt；多轮/回显 challenge 报错，避免密码泄漏到 OTP 等提示。
- SSH 握手期间监听 context，取消时关闭连接并返回标准 context 错误。
- SSH 地址支持省略端口（默认 22）并校验端口/主机格式；非法 WinRM 端口不再静默回退。

### 修复

- WinRM `negotiate` 不再静默降级为 NTLM，而是与 `kerberos` 一样返回 `CodeProtocolUnsupported`，避免调用方误以为启用了 Kerberos。
- `RunSSHCommand` 在 `client.NewSession()` 阶段也响应 context 取消；此前对端不响应 channel-open 时可能超过调用方超时仍阻塞。
- SSH 地址拒绝主机名中的空白字符（如 `host :22`），此前会通过校验并在拨号阶段才失败。
- WinRM 对方括号 IPv6（如 `[::1]`）返回针对性的配置错误，而不是误报“不要包含端口”。
- 移除 `ssh.ClientConfig.Timeout` 的无效赋值：`NewClientConn` 不读取该字段，握手超时由连接 deadline 控制（行为不变）。
- 修正 README 中“客户端证书能组成有效证书链”的表述：实际只校验证书与私钥可解析且匹配。

### 兼容性说明

- `WinRMConfig.Transport` 为 `negotiate` 时不再按 NTLM 处理，而是返回 `CodeProtocolUnsupported`；如目标使用 NTLM，请显式设置 `ntlm`。该包尚未发布，不涉及线上迁移。
- `WinRMConfig` 新增 `AllowInsecureHTTP`，默认 `false`。此前默认可构造 HTTP 客户端；升级后需显式放行。
- `DialSSH` 的 `CodeMissingParam` 场景保留；WinRM 缺少主机/用户改为 `CodeMissingParam`，与 SSH 一致。
- `DialSSH` 未配置 `HostKeyCallback` 时在拨号前返回 `CodeConfigError`，仍保持 fail-closed。
- `RunSSHCommand` 创建 session 失败改为 `CodeSSHConnectionFailed`；`ParseHostKey` 格式错误改为 `CodeInvalidFormat`。
- `SSHAuthConfig` 新增 `OnPrivateKeyError`，为向后兼容的可选字段。

### 测试

- 覆盖率提升到 89%+，新增加密私钥、默认密钥、agent、上下文取消、WinRM TLS 校验/HTTP 守卫、错误码与交叉编译测试。
- 新增 session 创建阶段取消、Probe 取消、显式私钥错误回调、SSH 地址空白/方括号 IPv6 与 WinRM TLS 集成测试。
