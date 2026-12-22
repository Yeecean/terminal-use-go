# SSH MCP 最小批次

- 类型：Building
- 日期：2026-12-20
- 依据：`RULE.md`、`workdocs/plans/ssh-module.md`
- 范围：SSH MCP P2 的最小接入，不修改基准 `internal/mcp/tools.json`

## 实现

新增显式 `--ssh-config` 启动开关。参数为空时保持原有 13 个工具和启动路径；
参数非空时严格加载管理员配置，确认 OpenSSH 可执行文件存在后追加独立 schema
中的四个工具：`ssh_hosts`、`ssh_connect`、`ssh_list`、`ssh_disconnect`。

`ssh_connect` 只接受配置中的 host alias。key、agent、interactive 使用已有固定
OpenSSH argv 边界，并通过 `session.Manager.CreateManaged` 创建交互 PTY，再由同一个
`attach.Hub` 建立人工 Attach endpoint。SSH session 与普通 session 共用 ID、容量、
清理和 keep-alive 语义。`ssh_list` 返回受管 session 的 alias、ID、状态和已有 Attach
提示，不返回屏幕内容或凭据相关字段。

当前批次不实现自动 password broker。配置中的 password host 明确返回
`errorCode: "unsupported_auth"`、`status: "failed"`，且不会创建 session。连接完成
没有安全的本地认证证据，因此结果只返回 `connecting`、`disconnected` 或 `unknown`，
不伪造 `connected`。断开的 session 保留可列出的最终状态，但不会作为 `reuse=true`
目标。

## 修改文件

- `internal/mcp/ssh.go`：配置启用、四个 handler、managed session 和 Attach 接入。
- `internal/mcp/tools_ssh.json`：独立 SSH schema。
- `internal/mcp/ssh_test.go`：无配置兼容、工具注册、结果脱敏和 password 拒绝测试。
- `cmd/terminal-use/main.go`、`cmd/terminal-use/main_ssh_test.go`：CLI 开关及绝对路径
  校验测试。
- `README.md`：开关、示例配置和当前认证边界。

## 验证

已运行：

```sh
go test ./internal/mcp
go test ./cmd/terminal-use
go vet ./internal/mcp ./cmd/terminal-use ./internal/ssh ./internal/session
```

结果：以上命令通过。未执行真实远端 SSH 认证、自动 password、Windows 原生
OpenSSH/ConPTY 或 Askpass 门禁；这些验证不属于本最小批次，不能由本地编译替代。
