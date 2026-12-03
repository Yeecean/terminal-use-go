# P2 产品 MCP 与 Attach CLI 联通

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 4 节。

产品服务创建会话时同步创建该 ID 的受限 Named Pipe，创建响应给出可直接在 PowerShell 运行、固定本服务管道的 Attach 命令；销毁同步关闭该管道，stdio 结束时先关管道和客户再关闭 Session Manager。`terminal-use attach <id> [--socket PATH] [--resize]` 支持明确管道或按 ID 发现，存在多个匹配时拒绝猜测。默认不改变会话尺寸；开启 `--resize` 时同步当前 console 尺寸并轮询传播后续变化。客户端使用 Windows 控制台 Raw Mode 和 VT 输出，支持 UTF-8、双向字节与 `Ctrl+]`，结束时恢复输入/输出模式、代码页、显示模式及光标。

实机测试从真实产品 MCP 创建 PowerShell，并在另一个 Windows ConPTY 中运行实际 Attach exe：附着看到已有独立计算输出，通过 Attach 执行另一计算及中文输入，MCP 读取同一会话；分别验证默认不缩放、开启后 70×24 和窗口改变后 75×22，Ctrl+] 脱离后从同一 MCP 继续操作。附着客户端外层辅助程序在同一 console 中读取执行前后输入/输出模式及代码页，检查均恢复。额外保持一个 Named Pipe 连接并关闭 MCP stdio，验证管道关闭和持有的子进程句柄已退出。普通产品测试两轮、产品 exe 和测试进程均启用 race 的测试以及 `go vet ./...` 通过。临时 overlay 移除输入模式恢复后，同一 console 辅助程序以状态未恢复退出 1，产品测试失败。

单机多客户端、慢客户端与重建的管道层测试见 `workdocs/building/p2-attach-named-pipe-server.md`。此处的 console 是 Windows ConPTY 实机测试，并非另一台物理 Windows 机器；跨用户 ACL、外部客户端、发布包和 Skill 仍待验证。直接在 GUI 终端中手工体验以及异常强制终止进程后系统级模式恢复尚未覆盖。
