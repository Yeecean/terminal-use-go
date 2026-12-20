# SSH alias 与 server_alive 验收

- 类型：Audit
- 日期：2026-12-20
- 实现记录：[ssh-alias-server-alive.md](../building/ssh-alias-server-alive.md)

## 结论

通过。当前 Linux `amd64` 构建通过授权 Windows OpenSSH 远端的 managed SSH
组件联测。`ssh_config_alias` 能通过独立的 `--ssh-open-config` 启动，真实 OpenSSH
argv 带有按 host 配置传入的 `ServerAliveInterval=1` 和 `ServerAliveCountMax=3`。

## 证据

使用 terminal-use stdio MCP 组件完成：

1. `ssh_hosts` 列出 alias。
2. `ssh_connect` 建立 managed session 并返回 Attach 命令。
3. 通过隐藏的密码交互完成 Windows OpenSSH 认证。
4. 进程检查确认真实 argv 含 `-F`、严格 host key 选项、`ServerAliveInterval=1`
   和 `ServerAliveCountMax=3`。
5. 等待多个 server-alive 周期后，`$env:USERNAME` 返回 `haoyang`，`hostname`
   返回 `Yeecean-Y7000P`。
6. `ssh_disconnect` 后 `ssh_list` 为空，组件退出码为 0。

## 未覆盖

- 没有 Windows 真机上的独立服务日志或 packet trace，server-alive 的网络探测以
  真实进程 argv、空闲保持和后续命令成功作为证据。
- 未执行网络丢包、服务端拒绝 global request 或连续失败阈值的真实故障注入。
- Linux password backend 的 keepalive 由本地 SSH server 单测覆盖，未在本次 Windows
  alias 联测中使用，因为 alias 当前限定为 key、agent 或 interactive 认证。
- 真实目标信息按授权测试记录保存于本地执行环境，本审计不记录密码或临时凭据。
