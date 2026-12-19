# 进程与 PTY 生命周期独立复审

- 类型：Audit
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 复审范围：`5e5a6a6..1fd6438` 中 `internal/terminal` 的 Linux 进程与 PTY 生命周期，主要来源提交 `77df7be`
- 修复记录：[进程与 PTY 生命周期修复](../building/review-process.md)

## 范围与方法

按原提交独立检查 `terminal.go`、`terminal_linux.go` 与 `linux_test.go`，重点核对：

- PTY master 非阻塞读写、eventfd 唤醒、EOF/EIO、Close 时阻塞读写退出与 FD 回收。
- shell 前台/后台作业、command 后台子孙、自然退出、主动 Close、销毁、硬重置和服务停机的进程清理。
- `SIGTERM` 投递、忽略 TERM/HUP 后的强杀、PTY 关闭与 HUP 语义。
- 主进程回收前后的 PID/PGID/SID 复用窗口，以及 pidfd、`/proc` 或 `waitid` 受限时的降级边界。
- 清理是否只作用于自有 PTY 会话，是否可能误杀无关进程组。

复审前现有测试均通过，但测试只覆盖 command 会话中与 shell 同进程组的后台作业。

## 发现与处理

### 漏清理交互式后台作业

原 `stopProcess` 只向 `TIOCGPGRP` 返回的前台进程组和 shell 进程组发送信号。交互式 shell 启用作业控制后，后台作业拥有独立进程组；主动 Close 或 shell 自然退出时，该进程组不会被信号覆盖，忽略 HUP 的后台作业持续存活。

新增 `TestLinuxCloseCleansInteractiveBackgroundJob` 与 `TestLinuxNaturalShellExitCleansInteractiveBackgroundJob`，修复前分别复现后台进程在 Close 和自然退出后存活。修复后在 leader 未回收的屏障内按会话清点并终止成员，再回收 leader。

### command 后台子孙及自然退出泄漏

原 `afterProcessExit` 在 leader 已回收后不补发信号，以避免 PGID 复用误杀。该选择留下了自然退出时忽略 TERM/HUP 的后台子孙，`Terminal.Wait` 返回后子进程仍可存活。

新增 `TestLinuxCommandExitCleansStubbornBackgroundDescendant`，修复前复现后台进程在 shell 自然退出后存活。修复后先在 `waitid(..., WEXITED|WNOWAIT)` 返回、leader 仍为未回收僵尸时清理剩余会话成员，再调用 `cmd.Wait` 回收，因此 shell 组信号始终有未回收 leader 锚定。

### 精确投递与安全降级

修复中不再对任意 PID 使用裸 `kill(pid)`：

- 始终向由未回收 leader 锚定的 shell 组 `-sid` 发送 TERM/KILL，保证 shell 及 command 同组子孙被覆盖，避免漏掉 leader 导致 Close 永等。
- 其他会话成员经 `/proc` 与 `unix.Getsid` 枚举，使用 `pidfd_open` 固定后在发送前复核会话，再以 `pidfd_send_signal` 精确投递。
- pidfd 不可用、EMFILE 或 `/proc` 不可读时保留 shell 组保底并设置固定 300 ms 宽限期，不退回裸 `kill(pid)`。
- `waitid` 返回 ECHILD 时在回收分支前标记已处理，不再发信号；其他等待错误的受控降级只使用 `cmd.Wait` 与 `os.Process.Signal/Kill`，不发送会话组信号。

## 复核结果

| 检查项 | 结论 | 证据 |
|---|---|---|
| shell 前台/后台 TERM 投递 | PASS | `TestLinuxCloseSendsTermToForegroundAndBackgroundJobs` 验证两个独立作业均执行 TERM trap 并退出 |
| 交互式后台作业 Close/自然退出 | PASS | `TestLinuxCloseCleansInteractiveBackgroundJob`、`TestLinuxNaturalShellExitCleansInteractiveBackgroundJob` |
| command 后台子孙 | PASS | `TestLinuxCommandExitCleansStubbornBackgroundDescendant`，忽略 TERM/HUP 后经宽限被 KILL |
| 无关进程保护 | PASS | `TestLinuxCloseSparesUnrelatedProcess` 中独立进程组在 Close 后仍运行 |
| pidfd 不支持/EMFILE、`/proc` 不可读 | PASS（故障注入） | `TestLinuxTerminationFallbackKeepsLeaderAnchored` 验证 leader 与同组顽固子孙均被清理，Close 在 5 秒内返回 |
| 销毁与硬重置 | PASS（复用终端 Close） | `internal/session/linux_test.go` 的默认 shell 清理、command 硬重置及 shell 恢复测试通过 |
| 停机 | PASS | `TestLinuxStdioSIGTERMUnblocksTTYInput`、`TestLinuxStdioSIGTERMWithInflightWait` 经 race 运行通过 |
| FD 与阻塞 I/O | PASS | 原有 `TestLinuxPTYNonblockingAndInterruptibleRead`、`TestLinuxRepeatedCloseReleasesDescriptors` 等全包测试通过 |
| 残留进程 | PASS（受测用例） | 测试结束后扫描 `sleep 60`、`signal-job.sh` 与测试进程，无自建残留 |

## 实际验证命令

环境：Linux `amd64`，Go `1.27.3 linux/amd64`。

| 命令 | 真实结果 |
|---|---|
| 修复前：`go test -count=1 -v ./internal/terminal -run 'TestLinux(CloseCleansInteractiveBackgroundJob\|NaturalShellExitCleansInteractiveBackgroundJob\|CommandExitCleansStubbornBackgroundDescendant\|CloseSparesUnrelatedProcess)$'` | FAIL，三个后台进程泄漏用例复现，无关进程用例通过 |
| `go test -count=1 ./internal/terminal ./internal/session` | PASS，`internal/terminal`、`internal/session` |
| `go test -race -count=3 ./internal/terminal` | PASS，13.798s |
| `go test -race -count=1 ./internal/session` | PASS，2.037s |
| `go test -race -count=1 ./cmd/terminal-use -run 'TestLinuxStdioSIGTERM(UnblocksTTYInput\|WithInflightWait)$'` | PASS，2.774s |
| `go vet ./...` | PASS，无诊断 |
| `GOOS=windows GOARCH=amd64 go vet ./...` | PASS，无诊断 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-process-review-linux ./cmd/terminal-use` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-process-review-windows.exe ./cmd/terminal-use` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/terminal -o /tmp/terminal-process-review-windows.test.exe` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/session -o /tmp/session-process-review-windows.test.exe` | PASS |

共享工作区并发修改期间，`cmd/terminal-use` 的停机定向 race 测试首次曾超时一次；对应文件由其他负责人修改，本提交未触及。随后单独 no-race、单独 race 及最终批量命令均通过。

## 未覆盖与风险

- **HUP 语义**：主动 Close 和自然退出清理使用 TERM 后 KILL，不主动发送 SIGHUP。`TestLinuxCloseSendsTermToForegroundAndBackgroundJobs` 注册了 TERM/HUP 两个 trap，并断言实际收到 TERM；PTY 最终关闭时的内核 HUP 未作为独立公开 API 场景断言。
- **降级路径为故障注入验证**：pidfd 不支持（ENOSYS）、描述符耗尽（EMFILE）和 `/proc` 不可读（EACCES）通过替换内部调用注入，未实际降低进程 RLIMIT、运行受限 seccomp/旧内核或卸载 `/proc`。
- **降级能力边界**：pidfd 不可用或 `/proc` 不可读时，shell 组信号可保证 shell 及 command 同组子孙退出，Close 不会因漏掉 leader 永等；交互式 shell 中独立后台进程组可能残留。EMFILE 与 EACCES 会作为错误返回，ENOSYS/EINVAL 作为内核能力降级不污染正常退出结果。
- **waitid 错误分支**：正常路径每次测试均走 `waitid(WNOWAIT)`；非 ECHILD 错误分支只做代码审查，未注入故障执行。该分支使用 `cmd.Wait` 与 `os.Process.Signal/Kill`，不会在不可锚定时发送数字进程组信号。
- **会话逃逸**：主动调用 `setsid` 脱离 PTY 会话的守护进程不在清理范围；切换为其他 UID 且不可枚举/不可发信号的子进程也无法由当前 UID 保证清理。
- **单次枚举边界**：清理在开始时枚举会话成员并对固定成员等待最多 300 ms；在收到 TERM 后立即另建独立进程组的恶意作业未做压力测试。
- **Windows 真机**：仅完成 Windows 目标编译、测试编译和交叉 vet，未在 Windows 真机运行。
