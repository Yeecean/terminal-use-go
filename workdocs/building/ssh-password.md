# SSH 自动 password 当前构建记录

- 类型：Building
- 日期：2026-12-20
- 状态：当前实现已保存并提交；本记录不把未覆盖的平台或未完成 P0 验证标记为通过。

## 当前代码范围

- `internal/ssh/askpass.go` 与 Linux 实现增加一次性 Unix socket broker/helper 边界：请求绑定 nonce、目标、用途、有效期和一次性使用，未知 prompt 拒绝；密码不进入 SSH argv、PTY 或 helper 日志。
- `internal/ssh/launcher.go` 增加受控 password argv 模式；普通 key、agent、interactive 路径保持原入口。
- `internal/session/manager.go` 增加 managed session 的 `Ready` 认证证据回调和 `connected` 状态。
- `internal/mcp/ssh.go` 与 CLI 增加 `--ssh-credentials`，自动 password 主机没有凭据文件时拒绝；password 连接使用 OpenSSH verbose authentication 事件作为连接成功证据。
- 无 `--ssh-config` 时仍注册原 13 个工具。

## 验证

已执行并通过：

```text
go test ./...
gofmt -w <本次修改的 Go 文件>
git diff --check
```

本记录对应提交前的代码回归验证。后续完整 race、vet、构建和真实 loopback password sshd P0 验证未在本次停止扩展前完成，不能据此宣称自动 password 已通过完整验收。

## 平台边界

- Linux：实现了 Unix socket broker/helper 代码并通过 Go 单元回归；真实正确/错误密码 loopback `sshd` 认证证据本次未完成，状态为 **未覆盖**。
- Windows：使用 build tag 明确返回 `ErrAskpassUnsupported`；没有 Windows 真机、Named Pipe、ACL、OpenSSH `ssh.exe` Askpass 强制语义或 ConPTY 证据，状态为 **BLOCKED**。Linux 结果不外推为 Windows 通过。
