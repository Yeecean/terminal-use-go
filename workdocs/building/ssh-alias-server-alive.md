# SSH alias 与 server alive 参数接入

- 类型：Building
- 日期：2026-12-20
- 范围：`--ssh-open-config`、OpenSSH alias argv、host server alive 参数、针对性测试和 README。
- 依据：[工作规则](../../RULE.md)、[SSH 模块规划](../plans/ssh-module.md)。
- 状态：代码、完整 Linux/交叉构建和授权 Windows 远端组件联测完成，待提交。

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

结果：上述针对性测试、完整仓库 race、Linux vet、Linux 无 CGO 构建、Windows amd64 无 CGO 构建和 Windows 目标 vet 均通过。测试覆盖 launcher 默认值、显式 `0` 和自定义值，MCP alias 配置门禁和 `-F` argv，Go password backend 的 keepalive global request、参数校验、停止、连续失败阈值和 count 为 `0` 的持续探测语义。

## 真实远端组件联测

使用当前构建的 `terminal-use` stdio MCP 组件连接一台已授权的 Windows OpenSSH
目标 `100.99.15.115:2222`。测试临时生成独立的 managed JSON、OpenSSH alias 配置和
`known_hosts`，密码通过 PTY 隐藏输入，没有写入命令行、环境变量、报告或本记录。

实际覆盖：

- `ssh_hosts` 展示 `win-real-alias`，目标保持为配置 alias。
- `ssh_connect` 使用 `--ssh-open-config` 的 alias 启动真实 OpenSSH 进程。
- 真实子进程 argv 包含 `-F <临时 OpenSSH 配置>`、`ServerAliveInterval=1` 和
  `ServerAliveCountMax=3`，同时保留严格 host key 选项。
- 认证后等待超过多个 1 秒探测周期，再通过 `terminal_type` 执行
  `$env:USERNAME` 和 `hostname`。输出分别为 `haoyang` 和 `Yeecean-Y7000P`。
- `ssh_list` 在空闲期间仍列出会话。`ssh_disconnect` 返回 `disconnected`，随后
  `ssh_list` 为空，组件进程退出码为 0，stderr 为空。

该联测证明 alias 配置、真实 OpenSSH 启动参数、认证后的会话保持、远端输出读取和
显式清理路径可用。它没有模拟网络丢包或强制服务端拒绝 keepalive，因此不能替代
断链失败阈值的真实网络故障注入。

## 真实断链失败阈值联测

第二次组件联测使用同一授权 Windows OpenSSH 目标和另一个隔离 alias。管理员提供的
OpenSSH 配置使用本地 `ProxyCommand`，代理在认证、PTY 建立和 `hostname` 命令完成后
继续保持 TCP 连接，但在第 8 秒起丢弃所有服务端回包。managed 配置使用
`server_alive_interval_seconds=1` 和 `server_alive_count_max=2`。

实际结果：

- 认证成功，`hostname` 返回 `Yeecean-Y7000P`。
- 网络黑洞触发后，`ssh_list` 返回该会话的 `status=disconnected`。
- `terminal_read` 的最终屏幕包含 `Timeout, server 100.99.15.115 not responding.`。
- `ssh_disconnect` 返回 `disconnected`，随后 `ssh_list` 返回空列表。
- MCP 组件退出码为 0，stderr 为空，临时配置、known_hosts 和代理材料所在目录已删除。

该测试证明 OpenSSH 的真实失败阈值能通过 managed session 传播为断开状态，并完成
终端、Attach 和临时材料清理。代理模拟的是服务端回包黑洞，没有模拟物理链路断开、
RST 或服务端主动拒绝 keepalive request。
