# P1 Windows Shell 静默降级的慢命令实测

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 4 节。

在已就绪的真实 PowerShell 中提交静默 5 秒后才生成 `p1-slow-42` 的命令。`WaitCommand` 先返回 `Quiet` 与 `Fallback`，此时最终输出行尚未出现；稍后在同一会话读到该行。这证明 Windows Shell 的 2 秒静默只代表输出暂时停止，不代表内部命令已完成。普通和 race 测试均通过。

临时 overlay 将最小静默时间改为 6 秒，原测试在命令实际输出之后才返回并报告 `command completed before fallback`，退出 1。
