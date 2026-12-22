# SSH 自动 password helper 路径修复记录

- 类型：Building
- 日期：2026-12-20
- 状态：helper 路径修复已完成；Linux 真实 loopback password 联测未完成，不能标记 P0 通过。
- 依据：[RULE.md](../../RULE.md)、[ssh-password-integration.md](ssh-password-integration.md)

## 已修复

`internal/mcp/ssh.go` 不再把 OpenSSH 客户端路径传给 `AskpassBroker.Env`。`ConfigureSSH` 启动时固定当前 `terminal-use` 可执行文件的绝对路径，password session 将该路径写入 `SSH_ASKPASS`。因此 OpenSSH 调用的是 terminal-use 的私有 helper 入口，而不是 `/usr/bin/ssh`。

`cmd/terminal-use` 只在 broker helper 环境存在且 argv 符合 OpenSSH 单 prompt 形状时进入 helper 模式。Linux helper 继续通过私有 Unix socket 请求密码，并保留 nonce、目标、用途、精确 password prompt、有效期和一次性消费校验。密码没有进入 argv、环境、PTY 或日志。

认证 ready 错误现在分类为 `authentication_failed` 或 `host_key_rejected`；严格 host key 校验仍由固定 SSH argv 执行，host key 未通过时不会向 broker 请求密码。已有 session manager cleanup 会在启动失败、Ready 失败、取消、销毁和 manager 关闭时调用 broker cleanup。

## 已验证

已通过：

```text
go test -race ./...
go vet ./...
go build -o /tmp/terminal-use-linux ./cmd/terminal-use
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/terminal-use-windows-amd64.exe ./cmd/terminal-use
```

新增 Linux 单元检查确认 `SSH_ASKPASS` 使用固定 terminal-use helper 路径，并保持 `SSH_ASKPASS_REQUIRE=force`。

## 未完成与阻断项

- 尚未完成真实 loopback `sshd` managed MCP 集成：正确 password 返回远端标记、错误 password 分类失败、unknown/changed host-key 在密码交付前拒绝，以及成功/失败/取消后的 socket、helper、PTY 清理联测。
- `tests/ssh/password_integration.py` 仍不能作为本次修复的通过证据；当前工作区没有把 disposable OS password fixture 和 managed MCP 调用接入该探针。
- 上述 Go race、vet、Linux build 和 Windows amd64 cross-build 已通过；它们不替代下面尚未完成的真实 SSH 联测。
- Windows 自动 password 仍为 `ErrAskpassUnsupported`，维持 BLOCKED 结论。

本记录对应本地提交；不 push，不切换分支。
