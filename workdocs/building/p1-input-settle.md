# P1 输入后的输出稳定等待

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.Perform` 在执行传入的输入动作之前开始观察真实 PTY 字节，动作执行后等待输出静默，返回实际收到的字节数、耗时、超时、10 秒封顶及会话退出状态。默认静默窗口 200ms、最大等待 5000ms；调用方可提供覆盖值，最大等待超过 10 秒时截断并标记。参照上游稳定等待规则，尚无输出时先等待 `min(maxWait, max(idle*4, 1s))`，有输出后每批重新开始静默计时。最终退出后重新读取计数，包含已排空的末批数据。Context 取消仅结束本次调用。

真实 PowerShell 测试覆盖两批输出重置计时、无输出、持续输出至超时、字节计数、调用取消、超长最大等待被封顶以及取消后继续输入。临时 overlay 停止累计输出字节时，同一分批输出测试报告收到 0 字节并失败，退出 1。无 CGO 相关测试及 `go vet ./...`、race 等待相关测试通过。

P2 应在单个 `Session.Use` 边界内调用 `Perform` 并执行相应 TypeText、Paste、Press 或鼠标动作；此步骤提供等待机制，尚未接入 MCP 工具响应。
