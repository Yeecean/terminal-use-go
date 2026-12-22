# 并发与生命周期复审修复

- 类型：Building
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 范围：`cmd/terminal-use/main.go`、stdio 服务关闭路径及相关 Linux 回归测试
- 复审计划：[Linux 移植七次提交独立复审](../plans/linux-review.md)

## stdio 收到终止信号时被在途等待挂起

### 问题

`run` 在 `server.MCP.Run(ctx, &sdk.StdioTransport{})` 返回之后才关闭 Attach Hub 和 Session Manager。SDK 的关闭流程会等待在途请求完成，而 stdio 请求处理器的上下文默认不继承连接根上下文的取消。若此时存在一个长的 `terminal_wait`，服务收到 `SIGTERM` 后仍要等到等待匹配、超时或客户端断开才会返回，最长可拖延到请求的 10 分钟上限。

### 回归复现

新增 `TestLinuxStdioSIGTERMWithInflightWait`：

1. 启动真实 Linux 无 CGO 产品进程，初始化和创建 `/bin/sh` 会话。
2. 发送 `pattern` 永不出现、`timeoutMs=600000` 的 `terminal_wait`。
3. 等待 250 ms 后向服务进程发送 `SIGTERM`，要求 5 秒内正常退出。

修复前实际执行：

```text
go test -race -count=1 -timeout=25s ./cmd/terminal-use -run '^TestLinuxStdioSIGTERMWithInflightWait$'
--- FAIL: TestLinuxStdioSIGTERMWithInflightWait (7.68s)
    main_linux_test.go:591: stdio server did not exit after SIGTERM with an in-flight wait
FAIL
```

测试的进程退出通知使用关闭广播并记录 `cmd.Wait()` 结果，清理函数不会二次接收已消费的通道。

### 修复

在 `cmd/terminal-use/main.go` 中为信号上下文注册 `context.AfterFunc`。上下文取消时先调用 `manager.Close()`，终止所有会话并让在途 `terminal_wait`、`terminal_batch` 和慢速终端操作解除阻塞；随后调用 `hub.Close()` 关闭 Attach 端点。正常退出仍走原有顺序清理，重复的 `Manager.Close` 和 `Hub.Close` 保持幂等。

### 验证

| 实际命令 | 结果 |
|---|---|
| `go test -race -count=1 -timeout=30s ./cmd/terminal-use -run '^(TestLinuxStdioSIGTERMWithInflightWait\|TestLinuxStdioSIGTERMUnblocksTTYInput)$'` | PASS，3.169s |
| `gofmt -d cmd/terminal-use/main.go cmd/terminal-use/main_linux_test.go internal/session/linux_test.go` | 无输出 |
| `go test -race -count=1 -timeout=180s ./...` | 全部包 PASS（`cmd/terminal-use` 7.279s、`internal/attach` 2.936s、`internal/mcp` 1.761s、`internal/session` 1.755s、`internal/terminal` 5.714s） |
| `go vet ./...` | 退出码 0，无诊断 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/session ./internal/mcp ./cmd/terminal-use` | 退出码 0 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-concurrency-review.exe ./cmd/terminal-use` | 退出码 0 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-concurrency-review-session.test.exe ./internal/session` | 退出码 0 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-concurrency-review-cmd.test.exe ./cmd/terminal-use` | 退出码 0 |

## 未覆盖与限制

- Windows 仅完成交叉 vet、构建和测试编译，未在 Windows 真机运行。
- 未构造“连接仍保持但标准输出完全停止读取”的容量饱和场景验证 `terminal_wait` 进度通知；该风险记录在并发审计中。
- 本修复依靠服务收到取消信号后关闭 Session Manager 解除在途终端等待，不改变 MCP SDK 对普通请求取消的语义。
