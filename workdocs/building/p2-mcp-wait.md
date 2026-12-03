# P2 MCP 等待与命令会话退出

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 3 节。

注册 `terminal_wait`，通过 `View` 复用 P1 `WaitFor`，支持 command、quiet、pattern、显式零超时和零静默，pattern 优先于 until；超时以正常工具结果返回，携带进度令牌时每 150ms 通过 SDK 发送进度，停止等待时回收通知 goroutine。Windows Shell 的两秒静默降级明确说明只是推测；Command Session 使用进程退出码和最后画面。

真实产品 exe 的官方 MCP 客户端检查十个工具的 Schema 与 annotations；验证已有行的 pattern、pattern 优先、零超时、零静默、超时结果、令牌进度通知。一次性 PowerShell 命令输出独立行并退出 3，`terminal_wait` 报实际退出码、`terminal_read` 保留最终画面、输入失败；同 ID 硬重置后再次输出并退出 3。普通集成测试两轮、产品 exe 与测试进程均启用 race 的测试、`go vet ./...` 通过。临时 overlay 忽略 pattern 时，同一匹配优先断言报告超时并退出 1。

等待的正则兼容和单次回溯时限仍受 P1 记录的约束；用户取消请求由 MCP 请求 Context 传播，并不关闭会话。HTTP 中的网络中断场景待 P3 验证。
