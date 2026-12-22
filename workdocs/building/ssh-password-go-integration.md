# Go SSH password integration

- 类型：Building
- 日期：2026-12-20
- 状态：Linux 真实 managed password 探针通过；完整 race/vet/build 结果见下文

## 目标

`tests/ssh/password_go_probe.py` 验收 managed SSH 的 Go password backend。它通过
terminal-use 的 stdio MCP 入口调用 `ssh_hosts`、`ssh_connect`、terminal tools、
`ssh_disconnect` 和 `ssh_list`，因此覆盖 credentials provider、managed session 和
远端 PTY，而不是只测试一个孤立的 Go 函数。

## 隔离夹具

探针不读取 `SSH_PASSWORD_PROBE_PASSWORD`，也不要求用户提供账户密码。每次运行在
一个 0700 临时目录中随机生成：

- password 和错误 password；
- ed25519 sshd host key 及错误 host key；
- `known_hosts`、错误 `known_hosts`、sshd 配置、managed SSH 配置和 0600 credentials JSON；
- 一个临时编译的 `LD_PRELOAD` 共享库。

共享库只为当前本机用户的名字返回合成 shadow entry 和 `crypt(3)` SHA-512 hash，并
记录 shadow lookup 次数。它只注入 loopback `sshd`，不修改系统 shadow、系统密码或
本机用户配置。错误 host key 测试要求 lookup 次数保持不变，用于证明 host key 校验
先于 password 认证。

## 验收项

探针会验证：

1. managed password host 成功连接并得到 `GO_MANAGED_PASSWORD_REMOTE_MARK`；
2. 错误 password 返回 `authentication_failed`；
3. 错误 host key 返回 `host_key_rejected`，且没有 shadow lookup；
4. managed session 可 disconnect，失败连接不遗留 managed session；
5. 合成 password 不出现在 MCP 输出、子进程 argv/env 或探针报告；
6. sshd、MCP 进程及整个临时材料目录在结束时清理。

## 执行记录

以下命令用于真实验收：

```text
python3 tests/ssh/password_go_probe.py
go test -race ./...
go vet ./...
go build ./cmd/terminal-use
```

## 实际结果

`python3 tests/ssh/password_go_probe.py` 返回码为 `0`，报告为 `PASS`：

- `ssh_connect(good)` 返回 `connected`，terminal tools 观察到
  `GO_MANAGED_PASSWORD_REMOTE_MARK`；
- 错误 password 返回 `authentication_failed`；
- 错误 host key 返回 `host_key_rejected`，shadow lookup 次数没有增加；
- `ssh_disconnect` 返回 `disconnected`，之后 `ssh_list` 返回空会话列表；
- password 和错误 password 均未出现在 MCP 输出、子进程 argv/env 或报告中；
- sshd、MCP 进程和临时材料目录均已清理。

探针第一次连通运行发现 managed disconnect 的实现缺陷：Go stream 关闭时先关闭
`io.PipeReader`，读循环报告 `read PTY: io: read/write on closed pipe`。session 虽然
已从列表删除，MCP 却返回 `disconnect_failed`。`internal/ssh/password_client.go`
现改为先关闭 SSH transport，由输出泵自然关闭 pipe；只有 `StartStream` 尚未接管时
才直接关闭 pipe。修复后的真实探针已再次通过。

以下全量验证在本次修复后执行，均返回码 `0`：

```text
go test -race ./...
go vet ./...
go build ./cmd/terminal-use
```

`go test -race ./...`、`go vet ./...` 和 `go build ./cmd/terminal-use` 均通过。

Windows 自动 password 仍需要 Windows 真机上的 sshd、ACL、ConPTY 和协议实测，Linux
结果不能替代它。
