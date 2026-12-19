# Attach 独立复审修复

- 类型：Building
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 范围：`internal/attach/` 公共实现、Linux 实现及新测试
- 复审计划：[Linux 移植七次提交独立复审](../plans/linux-review.md)

## 客户端输入协程回收

### 问题

`RunClient` 在独立 goroutine 中直接调用 `os.Stdin.Read`。服务端发送 `Detach`、连接异常结束或上下文取消时，主循环可以返回，但阻塞中的标准输入读取不会收到取消信号。在库调用和复用进程中，该 goroutine 会一直存活到终端再有输入或关闭为止。

### 修复

- Linux 输入读取改为以 100 ms 超时轮询标准输入文件描述符。每次轮询前检查上下文，就绪后直接读取，保留 EOF、EINTR 和 EAGAIN 处理。
- `RunClient` 返回前取消上下文、关闭连接，并等待输入协程及连接监视协程退出。
- Windows 的输入钩子继续直接调用原 `os.File.Read`，退出等待保持原有无阻塞行为，避免改变 Windows 控制台语义。

### 回归测试

`TestRunClientReleasesInputAfterServerDetach` 用阻塞管道替换标准输入，服务端发送 `Detach` 后调用 `RunClient`。返回后向管道写入一个字节，并断言该字节仍留在管道中，从而证明输入 goroutine 已退出而不再消费后续输入。

`TestRunClientContextCancelBoundsBlockedInput` 保持服务端连接不关闭，在标准输入阻塞时取消上下文，要求 `RunClient` 在 1 秒内返回 `context.Canceled`。该用例约束输入 goroutine 的退出时间。

### 验证

| 命令 | 结果 |
|---|---|
| `go test -race -count=1 -timeout=20s -run '^TestRunClient(ReleasesInputAfterServerDetach|ContextCancelBoundsBlockedInput)$' -v ./internal/attach` | PASS |
| `go test -race -count=1 ./internal/attach` | PASS |
| `go vet ./internal/attach` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/attach` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/attach -o /tmp/terminal-use-attach-review-windows.test.exe` | PASS |

Windows 原生运行未执行，当前主机为 Linux amd64。未使用真实第二个 UID 实测拒绝连接，仍以现有 UID 比较测试与代码审查为依据。
