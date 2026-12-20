# SSH alias 与 server alive 参数接入

- 类型：Building
- 日期：2026-12-20
- 范围：`--ssh-open-config`、OpenSSH alias argv、host server alive 参数、针对性测试和 README。
- 依据：[工作规则](../../RULE.md)、[SSH 模块规划](../plans/ssh-module.md)。
- 状态：代码与完整 Linux/交叉构建验证完成，未提交。

## 实现

- 新增管理员启动参数 `--ssh-open-config`。它必须是绝对路径，并且与 managed `--ssh-config` JSON 路径分开。传入相同路径会被拒绝，避免把 managed JSON 误交给 OpenSSH。
- `ConfigureSSH` 在存在 `ssh_config_alias` 时要求该路径，并将它固定传给 `NewLauncher`。alias 目标使用 `-F <openSSHConfig>` 和 alias 单独作为目标，仍保留严格 host key、指定 known_hosts、禁用全局 known_hosts 和 `UpdateHostKeys`。
- alias 目前限定为 key、agent、interactive 认证。密码 host 继续走 Go `x/crypto/ssh` backend，并使用独立的 SSH global request keepalive 实现 server_alive 语义。
- `server_alive_interval_seconds` 和 `server_alive_count_max` 从每个 host 传到 launcher argv，也传入 Go password backend。默认仍为 `30/3`，未设置新 LaunchSpec 字段的旧调用者也保留该默认值。OpenSSH launcher 传递对应的 `ServerAlive*` 选项。Go backend 使用 `keepalive@openssh.com` global request，interval 为 `0` 时禁用探测，count 为 `0` 时不因连续失败主动断开，非零 count 达到阈值时关闭并清理会话。

## 验证

已执行：

```sh
gofmt -w internal/ssh/launcher.go internal/ssh/launcher_security_test.go \
  internal/ssh/password_client.go internal/mcp/ssh.go internal/mcp/ssh_test.go \
  cmd/terminal-use/main.go
go test ./internal/ssh ./internal/mcp ./cmd/terminal-use
go test -race ./internal/ssh ./internal/mcp
go vet ./internal/ssh ./internal/mcp
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/terminal-use-alias-serveralive-linux ./cmd/terminal-use
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-alias-serveralive-windows.exe ./cmd/terminal-use
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...
```

结果：通过。测试覆盖 launcher 默认值、显式 `0` 和自定义 server alive 值，MCP alias 缺少独立 OpenSSH 配置时拒绝，提供独立配置后生成 `-F` alias argv，并保留 `0/0`。Go password backend 的本地 SSH server 测试确认收到 `keepalive@openssh.com`，单元测试覆盖参数校验、停止、连续失败阈值和 count 为 `0` 的持续探测语义。

结果：上述针对性测试、完整仓库 race、Linux vet、Linux 无 CGO 构建、Windows amd64 无 CGO 构建和 Windows 目标 vet 均通过。

尚未执行：Windows 真机运行、alias 真实远端连接，以及真实公网或远端 SSH server 的 keepalive 断链交互。按照本次请求尚未提交或 push。
