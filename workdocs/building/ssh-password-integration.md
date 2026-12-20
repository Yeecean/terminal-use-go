# Linux SSH password 集成验收记录

- 类型：Building
- 日期：2026-12-20
- 状态：**修复前历史记录：P0 BLOCKED**；当前修复结果见 [ssh-password-fix.md](ssh-password-fix.md)。本记录保留修复前真实验证结果和阻断门禁，没有把普通 password 验收标成通过。

## 范围

本次检查针对自动 password 的真实 Linux 路径，使用当前用户可控的 loopback `sshd` 和合成临时材料。没有修改系统密码，也没有使用真实凭据。新增的 [password_integration.py](../../tests/ssh/password_integration.py) 会调用现有 [p0_probe.py](../../tests/ssh/p0_probe.py)，并把 password 结果单独作为门禁；generic Askpass 检查通过时，password 记录仍为 `BLOCKED` 就不能误报成功。

## P0 结果

已执行：

```text
python3 tests/ssh/p0_probe.py
```

结果：进程返回码 `0`，报告整体为 `PASS`，但其中 `password authentication success` 明确为 `BLOCKED`，原因是原探针没有可用的 disposable 本地 OS password fixture。因此该结果只证明了已有通用 Askpass、host key、PTY 和清理探针，不证明 managed SSH 普通 password 登录。

为确认 loopback 目标本身可用，另以临时用户态 `sshd` 夹具做了人工复现：`UsePAM no`，临时 `LD_PRELOAD` 只在 sshd 进程内提供合成 shadow/crypt 校验，OpenSSH `SSH_ASKPASS_REQUIRE=force` 登录成功并返回远端标记 `MARK`。该夹具未修改系统密码；临时目录在进程结束后删除。

## 阻断原因

修复前的 managed SSH 代码在 [internal/mcp/ssh.go](../../internal/mcp/ssh.go) 的 `passwordStart` 中调用：

```go
spec.Env = broker.Env(s.executable)
```

同一文件中的 `s.executable` 是固定的 OpenSSH 客户端路径（例如 `/usr/bin/ssh`），不是 `terminal-use` 主程序。Askpass 的 `SSH_ASKPASS` 因此指向 ssh 客户端；它不会进入 `RunAskpassHelper` 的私有 helper 分支，broker 也就无法为普通 password 流程交付密码。这是实现阻断，不是测试目标或 host key 的阻断。

在修复前，以下验收项均不得标记为通过：正确 password 登录并返回真实远端标记、错误 password 分类失败、unknown/changed host key 在交付密码前拒绝，以及成功/失败/取消/超时后的 broker/socket/PTY 清理联测。

## 未完成与下一步

- 修复前尚未设置正确的 `SSH_ASKPASS` helper 可执行文件路径；该项现由 [ssh-password-fix.md](ssh-password-fix.md) 记录。
- 尚未完成 managed MCP session 的真实 password 成功、失败分类和远端标记验收。
- 修复前尚未执行本任务要求的 `go test -race ./...`、`go vet ./...`、Linux build 和 Windows cross-build；修复后的结果见 [ssh-password-fix.md](ssh-password-fix.md)。
- Windows 仍按现有设计为 BLOCKED：没有 Named Pipe、ACL、Windows OpenSSH 强制 Askpass 或真机证据。

本记录对应本地提交；没有 push，也没有切换分支。
