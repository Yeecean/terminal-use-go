# 进程与 PTY 生命周期修复

- 类型：Building
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 范围：`internal/terminal/terminal_linux.go`、新增 `internal/terminal/process_linux_test.go`
- 对应审查：[进程与 PTY 生命周期独立复审](../audits/review-process.md)

## 问题与修复

原实现只在 leader 尚未回收时向前台进程组和 shell 进程组发 TERM/KILL。交互式 shell 的后台作业位于独立进程组，command 会话自然退出后的后台子孙也可能忽略 HUP；两者都可能在 Close 或自然退出后继续存活。若改在 leader 已回收后按 PGID 补发信号，又存在进程组 ID 复用的误杀风险。

修复只扩展 Linux 实现，未改 `terminal.go` 的公共生命周期接口：

- `waitProcess` 以 `unix.Waitid(P_PID, ..., WEXITED|WNOWAIT)` 等待 leader 退出但暂不回收。此时 PID/PGID/SID 仍被僵尸 leader 锚定，可安全执行会话清理，之后再调用原有 `xpty.WaitProcess` 回收。
- 清理先在 `lifecycleMu` 内完成并设置 `processExitHandled`；`Close` 使用同一锁，因此正常路径不会在回收后再次发组信号。
- 会话成员通过 `/proc` 目录与 `unix.Getsid` 枚举，未对每个进程读取或解析 `/proc/<pid>/stat`。
- 始终向未回收 leader 锚定的 shell 组 `-sid` 发 TERM，保证 shell 与 command 同组子孙得到覆盖。对其他会话成员使用 `pidfd_open` 固定，打开后及发送前用 `Getsid` 复核，再通过 `pidfd_send_signal` 投递；没有 pidfd 失败后裸 `kill(pid)` 的回退路径。
- 在固定 300 ms 宽限期内使用带绝对期限的 `poll` 等待已固定 pidfd；到期后向 shell 组和已固定成员发送 SIGKILL。pidfd 不支持、EMFILE 或 `/proc` 不可读时仍执行锚定 shell 组 TERM/KILL，Close 不会漏掉 leader 而永等。
- `waitid` 返回 ECHILD 时先标记已处理再进入回收等待；其他等待错误将平台置为 `reapWithoutBarrier`，降级为 `cmd.Wait` 配合 `os.Process.Signal/Kill`，避免回收后按数字进程组发信号。
- 启动阶段若后续初始化失败，也通过同一锚定会话清理后再等待并关闭 master。

## 回归测试

新增 `internal/terminal/process_linux_test.go`：

- `TestLinuxCloseCleansInteractiveBackgroundJob`：启用作业控制后，独立进程组的后台顽固进程在 Close 后退出。
- `TestLinuxNaturalShellExitCleansInteractiveBackgroundJob`：交互式 shell 自然 `exit` 后清理独立后台进程组。
- `TestLinuxCommandExitCleansStubbornBackgroundDescendant`：command 自然退出后，忽略 TERM/HUP 的后台子孙在宽限后被 KILL。
- `TestLinuxCloseSendsTermToForegroundAndBackgroundJobs`：前台与后台作业均注册 TERM/HUP trap，Close 后两者实际记录 TERM。
- `TestLinuxCloseSparesUnrelatedProcess`：独立进程组在终端 Close 后保持运行。
- `TestLinuxTerminationFallbackKeepsLeaderAnchored`：分别故障注入 pidfd ENOSYS、pidfd EMFILE、`/proc` EACCES，验证 leader 与同组顽固子孙仍被终止且 Close 有界返回。

每个用例都在进程创建后登记带 SID 校验的清理回调，失败时只终止自建进程，测试结束后另行检查无残留。

## 验证结果

| 命令 | 结果 |
|---|---|
| `go test -count=1 ./internal/terminal ./internal/session` | PASS |
| `go test -race -count=3 ./internal/terminal` | PASS |
| `go test -race -count=1 ./internal/session` | PASS |
| `go test -race -count=1 ./cmd/terminal-use -run 'TestLinuxStdioSIGTERM(UnblocksTTYInput\|WithInflightWait)$'` | PASS |
| `go vet ./...` | PASS |
| `GOOS=windows GOARCH=amd64 go vet ./...` | PASS |
| `CGO_ENABLED=0 go build -o /tmp/terminal-process-review-linux ./cmd/terminal-use` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-process-review-windows.exe ./cmd/terminal-use` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/terminal -o /tmp/terminal-process-review-windows.test.exe` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/session -o /tmp/session-process-review-windows.test.exe` | PASS |

未执行 Windows 真机运行。降级路径使用故障注入，未在真实旧内核、seccomp 限制或真实描述符耗尽环境中复测。
