# Windows 测试巩固与深度验证

Building · 2026-12-26 · `main`

## 目标

巩固 Windows `amd64` 测试覆盖与稳定性，补齐跨独立 HTTP MCP 客户端的 Keep-Alive 会话共享验证，并在 Windows 本机使用 MinGW `gcc` 执行双层 `-race` 竞态检测与发布包验收。

## 改动项

本次未修改任何生产代码，仅加固和补充 Windows 端到端测试：

- `WINDOWS/amd64/src/cmd/terminal-use/main_windows_test.go`：在 `TestProductStdioSessions` 中，冷启动 PowerShell 发送 `Write-Output ($pwd.ProviderPath)` 后先调用 `terminal_wait` 匹配 `^<quoted cwd>$`（15s 超时）再 `terminal_read`；计算结果校验在 `terminal_type` 未立即包含 `p2-result-42` 时补做 `terminal_wait`（10s 超时），消除高负载与 `-race` 下的偶发时序抖动。
- `WINDOWS/amd64/src/cmd/terminal-use/http_windows_test.go`：新增 `TestHTTPSharedSessionKeepAlive`，使用 `productExe(t)`（兼容源码构建、`P2_TEST_RACE_EXE=1` 与 `PRODUCT_RELEASE_DIR`）启动默认 `--keep-alive=true` 的 HTTP MCP 服务，验证客户端 A 创建会话并设置 `$winShared = 40` 后断开，独立客户端 B 连接后可在 `terminal_list` 看到该会话与 Named Pipe attach 命令、读取到 `win-http-shared-42`、并在 `terminal_destroy` 后确认 `No sessions`。

## 验证

环境：Windows `amd64`，Go `1.27.3 windows/amd64`，MinGW `gcc`（用于 `-race`）。

| 验证 | 结果 |
| --- | --- |
| `go vet ./...` | 通过（退出码 0） |
| `go test -count=1 ./...` | 全部通过（退出码 0；`WINDOWS/amd64/src/cmd/terminal-use` 41.192s） |
| `CGO_ENABLED=1 P2_TEST_RACE_EXE=1 go test -race -count=1 ./...` | 全仓 **0 DATA RACE**；`WINDOWS/amd64/src/cmd/terminal-use`（87.020s）、`terminalwin`、`internal/app`、`internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal`（91.255s）全部通过；`internal/ssh` 中 `TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes` 出现一次超时（见下方记录） |
| `CGO_ENABLED=1 go test -race -count=1 -v ./internal/ssh -run TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes` | 通过（0.04s） |
| `go test -count=3 ./WINDOWS/amd64/src/cmd/terminal-use -run "TestProductStdioSessions\|TestHTTPSharedSessionKeepAlive"` | 连续 3 次全部通过（71.778s） |
| `powershell -ExecutionPolicy Bypass -File .\WINDOWS\amd64\scripts\package-release.ps1` | 通过，生成 `terminal-use-0.2.1-go.1-windows-amd64.zip`（SHA-256: `e594f4a1c5bf51d79728cf9b3a0f46756ad35b2da6bd04ba2959e128c66e143e`） |
| `PRODUCT_RELEASE_DIR=...\WINDOWS\amd64\dist\terminal-use go test -v -count=1 ./WINDOWS/amd64/src/cmd/terminal-use -run "TestPackagedRelease\|TestHTTPTransport\|TestHTTPSharedSessionKeepAlive"` | `TestHTTPTransport`（1.82s）、`TestHTTPSharedSessionKeepAlive`（2.48s）、`TestPackagedRelease`（2.72s）全部通过 |

## 发现与未执行项

- **测试时序发现（未改）**：`internal/ssh/password_client_test.go:171-175` 的 `TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes` 直接等待 `<-term.Activity()`。若服务端输出在 `StartPasswordClient` 返回前已被 `readLoop` 消费并轮换 `activity` 广播通道，测试会错过信号并等待 2s 超时（本轮双层 `-race` 出现一次，单独 `-race` 重跑 0.04s 通过）。建议后续改为轮询输出或 `WaitPattern` 等待。
- **`TestProductNestedSSH`**：未执行，缺少两个已授权的 SSH 端点及测试凭据环境变量。
- **Windows `--ssh-credentials` NTFS ACL 校验**：仍未实现，当前按 P1 契约显式返回 `ErrUnsupportedPlatform`。
- **仍未覆盖**：key/agent 远程端到端验收、MFA/keyboard-interactive 专门流程、自动重连、物理链路异常及多系统账户场景。
