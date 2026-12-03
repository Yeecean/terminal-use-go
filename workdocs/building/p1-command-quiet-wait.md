# P1 命令退出与输出静默等待

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 4 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.WaitCommand` 对 Command Session 等待真实进程退出和最终画面排空，并返回退出结果；Windows 交互 Shell 使用至少 2 秒的输出静默降级，并返回 `Fallback`。`Terminal.WaitQuiet` 从请求开始计时，每批实际 PTY 输出更新时间，并向并发等待者通知活动；请求 Context 的取消和截止不关闭会话。静默参数限制为 0–10 秒，0 表示检查时无需等待静默时间。等待期间 VT 输出泵和画面读取继续运行。

真实 PowerShell 测试覆盖：两批输出间隔 400ms，第二批重新开始 500ms 静默窗口；持续输出时 650ms 请求截止；取消等待后同一 Command Session 仍能以退出码 3 结束，最终画面可读；交互 Shell 的 Command 等待至少 2 秒且标记降级。临时 overlay 去掉实际输出时间更新后，两批输出测试提前在 500ms 返回并失败，退出 1。另曾只去掉活动通知，测试仍通过：计时器醒来后会重新读取最后输出时间；这不是失败负例，不作为通知机制的验证。

`CGO_ENABLED=0` 下等待测试及 `go vet ./...` 通过；`CGO_ENABLED=1` 下等待和会话句柄测试的 race 运行通过。本步骤尚未实现 pattern 等待、上游 JavaScript 正则差异及工具层默认/最大超时；这些仍是 P1 后续任务。
