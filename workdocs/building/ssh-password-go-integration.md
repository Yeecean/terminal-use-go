# Go SSH password backend integration probe

- 类型：Building
- 日期：2026-12-20
- 状态：BLOCKED（环境没有可用于 OpenSSH password authentication 的本机账户密码）
- 关联实现：`internal/ssh/password_client.go`
- 探针：`tests/ssh/password_go_probe.py`

## 验证范围

探针会在 Linux 上创建临时 host key、隔离 loopback `sshd` 配置和 `known_hosts`，然后在仓库模块内生成一次性 Go harness，直接调用 `ssh.StartPasswordClient`。harness 向远端 PTY 写入 `printf 'GO_PASSWORD_REMOTE_MARK\\n'; exit`，只有读到远端 MARK 才返回成功。密码只从 `SSH_PASSWORD_PROBE_PASSWORD` 环境变量进入 harness，不写入命令参数或工作文档。

当前没有调用 MCP `ManagedCreate`。仓库只提供进程内的 managed session 边界；没有一个可从本地 shell 独立调用、同时能注入 credentials provider 的 managed API 命令。`internal/mcp/ssh.go` 的 password 路径最终调用的正是 `passwordStart` → `StartPasswordClient`，因此本探针验证了该 Go backend 入口；managed API 编排本身仍受上述凭据入口限制。

## 实际命令和结果

命令：

```text
python3 tests/ssh/password_go_probe.py
```

退出码：`2`

stdout：

```json
{
  "reason": "SSH_PASSWORD_PROBE_PASSWORD is unset; no OS-account password is available for sshd",
  "records": [],
  "status": "BLOCKED"
}
```

stderr：空。

这是前置阻塞，脚本没有启动 `sshd`、没有执行 Go harness，也没有声称正确密码登录成功。具体缺失项是：本机没有提供给隔离 `sshd` 使用的可验证 OS 账户密码；`p0_probe.py` 也明确记录了同类限制，不能用其 key/askpass 路径替代 password 成功证明。

## 清理结果

由于在临时目录、host key、`sshd` 和 harness 创建之前退出，没有产生需要清理的进程或临时材料。探针在实际进入 setup 路径时使用 `TemporaryDirectory`，并在 `finally` 中终止 `sshd`、必要时强制终止并删除一次性 harness 目录。

## 脚本检查

```text
python3 -m py_compile tests/ssh/password_go_probe.py   # exit 0
git diff --check                                      # exit 0
```

这两条命令均无输出。未修改产品代码，未 push，未切换分支。
