# Go SSH password backend

- 类型：Building
- 日期：2026-12-20
- 状态：Go SSH 后端已实现；真实 OpenSSH `sshd` loopback 验收和 Windows 真机验收仍未完成，不能据此宣称跨平台生产验收通过。
- 依据：`RULE.md`、`workdocs/plans/ssh-module.md`。

## 实现

- 新增 `internal/ssh/password_client.go`，使用 `golang.org/x/crypto/ssh` 的 `ssh.ClientConfig.PasswordCallback` 完成普通 password 认证。
- 使用 `knownhosts.New` 严格校验管理员提供的 `known_hosts`；未找到或不匹配的主机密钥在认证前失败。连接和认证建立受 context、TCP dial timeout 及 SSH handshake deadline 约束。
- 请求 `xterm-256color` 远端 PTY，使用配置的列数和行数；stdout/stderr 合并到受控 terminal stream，输入写入 SSH stdin，`terminal.Resize` 转换为 SSH `window-change`。
- Session Manager 继续使用现有 `ManagedCreate`、VT、Attach、输入串行化、退出状态、关闭和资源回收路径。password host 不再把密码放入 OpenSSH argv、环境、PTY、Session metadata 或日志。
- `internal/terminal` 增加流式 terminal 后端，普通进程 PTY 路径保持原入口和语义。
- `internal/mcp/ssh.go` 仅将 `auth.type=password` 路由到 Go 后端；key、agent、interactive 继续使用 OpenSSH。纯 password 配置不再要求本机存在 OpenSSH 客户端。

## 依赖和许可证

根模块新增直接依赖 `golang.org/x/crypto v0.47.0`。该模块使用 Go 官方 BSD-3-Clause 许可证，许可证来源为模块内的 `LICENSE` 文件；发布时应把它加入实际产物的第三方许可清单。

## 已验证

`internal/ssh/password_client_test.go` 使用 loopback TCP 上的 Go SSH 测试服务器覆盖：

- 正确密码、严格 known_hosts、远端 PTY shell 输出和 resize；
- 错误密码分类为认证失败；
- 未知 host key 在认证前拒绝；
- context 取消后握手连接关闭。

这些测试不是系统 OpenSSH `sshd` 测试，不能替代规划书要求的真实 loopback `sshd` 验收。当前未完成项包括真实 `sshd` 的远端 shell 标记、错误密码、host-key 拒绝前密码交付证明，以及成功、失败、取消和销毁后的完整进程/PTY 观察证据。

本次命令验证结果：

- `gofmt` 和 `git diff --check`：通过；
- `go test -race ./...`：通过；
- `go vet ./...`：通过；
- Linux `go build ./...`：通过；
- `GOOS=windows GOARCH=amd64 go build ./...`：通过。

本机未完成真实 OpenSSH `sshd` loopback password 测试；当前测试服务器由 Go `x/crypto/ssh` 实现。Windows 代码路径可交叉编译，但没有 Windows 真机上的 x/crypto SSH、ConPTY/Attach 和 ACL 验收，因此 Windows 自动 password 仍记录为未完成。

密码只从 credentials provider 传入 Go SSH 客户端的短生命周期认证回调；password host 不创建 OpenSSH 子进程，因此密码不进入 argv、环境变量、terminal/session metadata 或诊断日志。现有凭据文件和内存中的密码材料仍受其原有权限与生命周期约束。
