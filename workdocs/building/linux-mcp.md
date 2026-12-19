# Linux MCP 入口与平台拆分

- 类型：Building
- 日期：2026-12-19
- 规划：[Linux 原生适配](../plans/linux-native.md)
- 范围：`cmd/terminal-use`、`internal/mcp`、`README.md` 及对应测试

## 变更

### 入口与平台差异

- 将 `cmd/terminal-use/main_windows.go` 提升为通用 `main.go`，保留 stdio、HTTP、`attach` 和 `skills-dir` 的原有流程及原有 `internal/attach` API 调用。
- 新增 `platform_windows.go` 与 `platform_unix.go`，分别提供默认 shell 帮助文案和 attach 端点名称。Windows 仍输出 `powershell.exe` / `pipe`；Linux 输出 `$SHELL, /bin/bash, or /bin/sh` / `socket`。
- 保留 `SIGINT`/`SIGTERM` 通知上下文。stdio 路径把 SDK 返回的 `context.Canceled` 归一为正常退出，随后关闭 Attach Hub 与 Session Manager。

### MCP 共享实现与 attach 提示

- 将无平台依赖的 `server`、`batch`、`input`、`screenshot`、`wait`、`http` 从 `_windows.go` 提升为通用 `.go` 文件，不改变 13 个工具、参数、默认值和 `tools.json`。
- 新增 `attach_notice.go` 统一生成 human attach 提示，平台命令和引用由 `attach_notice_windows.go` 与 `attach_notice_unix.go` 提供。
- Windows 保留 PowerShell 的 `& '...' attach ... --socket '...'` 形式，并将路径中的单引号按 PowerShell 规则写成两个单引号。
- Linux 输出 POSIX shell 可直接执行的 `'...' attach ... --socket '...'`，路径含空格或单引号时使用单引号闭合与 `'\''` 转义。
- attach 路径仍直接使用 `attach.Hub.Start` 的返回值，没有复制或改写 attach 层的路径与权限逻辑。

### 测试与文档

- 跨平台纯逻辑测试 `screenshot_test.go`、`wait_test.go` 由原 Windows 测试文件提升为通用文件。
- 新增 `attach_notice_windows_test.go` 与 `attach_notice_unix_test.go`，验证平台命令及单引号转义，Linux 用例同时通过 `sh -n -c` 检查语法。
- 新增 `http_security_test.go`，覆盖缺失/错误令牌、Host/Origin、4 MiB 请求、日志不输出令牌。
- 新增 `main_linux_test.go`，通过真实 Linux 二进制验证：
  - `skills-dir` 定位、缺失 skill 失败、`--help` 与 `attach --help`。
  - stdio 初始化、13 个工具 Schema/annotations 与上游基线一致、create/type/wait/read/resize/screenshot/soft reset/hard reset/destroy。
  - Linux attach socket 的 `0600` 文件、`0700` 目录、显式 `--socket`、无 `--socket` 发现、重连与 `Ctrl+]` 脱离、销毁后清理。
  - 命令会话退出码、退出后拒绝输入、最终画面截图与 hard reset 重跑。
  - 真实 PTY 作为 stdin 时阻塞读状态下发送 `SIGTERM`，服务在 5 秒内以退出码 0 结束。
  - HTTP 空令牌启动失败、无令牌请求 401、真实 HTTP MCP 创建会话、子 shell 中不可见 `TERMINAL_USE_HTTP_TOKEN`、日志不含令牌，以及 `SIGTERM` 退出。
- 重写 `README.md` 为 Windows amd64 与 Linux amd64 双平台说明，保留 Windows 打包、stdio、HTTP、attach、截图及限制信息，并补充 Linux shell、socket 权限、字体探测和无字体降级说明。

## 验证

环境：Linux amd64，Go 1.27.3，`/usr/bin/bash` 与 `/usr/bin/sh` 可用。

| 命令 | 结果 |
| --- | --- |
| `go test ./internal/mcp ./cmd/terminal-use -count=1` | 通过 |
| `go test -race ./internal/mcp ./cmd/terminal-use -count=1` | 通过 |
| `go vet ./internal/mcp ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-linux-check ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-windows-check.exe ./cmd/terminal-use` | 通过 |
| `GOOS=windows GOARCH=amd64 go vet ./internal/mcp ./cmd/terminal-use` | 通过 |
| `GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-mcp-windows.test.exe ./internal/mcp` | 通过 |
| `GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-cmd-windows.test.exe ./cmd/terminal-use` | 通过 |

## 未覆盖与协调事项

- 未在 Windows 真机运行本次构建和测试；Windows 侧证据为交叉无 CGO 构建、交叉 vet 和交叉测试编译。
- 未覆盖不同 Linux 发行版、无 CJK 字体但执行中文截图的画面验收、物理多用户恶意 socket 场景和真实 HTTPS 反向代理。
- 本记录仅包含 `cmd/terminal-use`、`internal/mcp` 与对应测试的验证；全仓 `go test -race ./...`、`go vet ./...` 和综合 Linux e2e 由统一协调验证记录。
