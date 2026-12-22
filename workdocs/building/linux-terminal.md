# Linux 终端与会话层适配

- 类型：Building
- 日期：2026-12-19
- 分支/基线：`feat/linux-support` / `5e5a6a6`
- 依据：[Linux 原生宿主适配](../plans/linux-native.md)

## 范围与实现

本记录只覆盖 `internal/terminal`、`internal/session`、`go.mod` 及许可证说明。MCP、Attach、CLI 和综合验收由各自负责人及协调者完成。

- 将输入、键鼠、按键编码、高亮、正则、读取、重置、结算、订阅、等待、截图与会话管理器从 `*_windows.go` 拆到平台无关文件，保留原有导出 API、13 个 MCP 工具所用接口、错误语义和 Windows ConPTY 后端。
- `terminal.go` 统一持有进程、PTY 与 VT 生命周期。`terminal_windows.go` 保留 ConPTY、句柄复制、等待与关闭行为。`terminal_linux.go` 使用 `creack/pty` 创建带控制终端的新会话，使用 VT 模拟器共享同一输出流与屏幕状态。
- Linux PTY 主端显式设为非阻塞，原始 `unix.Read`/`unix.Write` 结合 `unix.Poll` 与 eventfd 唤醒。`Resize` 使用 `TIOCSWINSZ ioctl`，不调用会复位非阻塞模式的 `os.File.Fd()`。关闭顺序先唤醒并等待读循环停止，再停止写循环，最后关闭主端与 eventfd，保证阻塞 I/O 可中断且不泄漏描述符。
- 进程退出后最多排空 100ms 尾部输出，随后唤醒并关闭主端。正常 `Close` 仅在主进程尚未回收时先向前台进程组和 shell 进程组发送 `SIGTERM`，300ms 后仍存活才发送 `SIGKILL`。主进程已回收时不发信号，避免进程组 ID 复用后误杀。
- Linux 默认 Shell 优先采用可执行的 `$SHELL`，否则依次回退到 `/bin/bash`、`/bin/sh`。显式 Shell 优先，支持登录参数与单参数 `-c` 命令。子进程默认注入 `TERM=xterm-256color`，显式 `Env` 可覆盖。
- 继承环境和显式覆盖中的 `TERMINAL_USE_HTTP_TOKEN` 均按不区分大小写过滤，不进入派生子 Shell。环境变量名和值继续校验空值、`=` 与 NUL。
- Windows 继续读取 `WINDIR/Fonts/msyh.ttc`。Linux 只在固定系统路径及用户字体目录探测 Noto CJK、文泉驿、Droid Sans Fallback 和 AR PL 字体，不启动 `fc-match` 等外部命令。找不到字体时返回空回退列表，截图仍由内置字体完成渲染。
- `go.mod` 将已有的 `github.com/creack/pty v1.1.24` 从间接依赖提升为直接依赖，`go.sum` 无需改动。`NOTICE` 补充 Linux PTY 直接依赖及运行时 CJK 字体的许可证与不分发说明。

## 测试覆盖

- `internal/terminal/linux_test.go`：Shell 与 Command Session、工作目录、显式环境、HTTP 令牌过滤、`TERM=xterm-256color`、3000 行最终输出排空与真实退出码；交互变量保持、Resize、软重置；阻塞读写中断、主端非阻塞标志在 Resize 后保持；进程组关闭；Close 后 `master.Stat()` 返回 `os.ErrClosed`；30 轮创建关闭的 `/proc/self/fd` 数量不增长；`WaitFor` 的 pattern/command 模式；PNG 截图及缺字体路径降级。
- `internal/session/linux_test.go`：默认 Shell、列表与销毁、Command Session 硬重置、Shell 退出后同 ID 恢复及新终端可用。
- 原有纯逻辑高亮测试改为通用文件名，以在 Windows 与 Linux 同时运行。Windows 专属测试继续保留 `_windows_test.go` 后缀。

## 验证记录

环境：Linux `amd64`，Go `go1.27.3 linux/amd64`，`CGO_ENABLED=0` 构建。以下命令均由本负责人实际执行并退出 0。

| 命令 | 结果 |
| --- | --- |
| `go test -count=1 ./internal/terminal ./internal/session` | 通过 |
| `go test -count=1 -race ./internal/terminal ./internal/session` | 通过 |
| `go vet ./internal/terminal ./internal/session` | 通过，无 copylocks 或其他告警 |
| `go vet ./...` | 通过 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-linux ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-windows.exe ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/terminal -o /tmp/terminal-windows.test.exe` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/session -o /tmp/session-windows.test.exe` | 通过 |
| `GOOS=windows GOARCH=amd64 go vet ./...` | 通过 |
| `go mod verify` | `all modules verified` |
| `go mod tidy -diff` | 无差异 |

## 未覆盖与限制

- 未在 Windows 真机执行测试二进制，只有 Windows 目标编译、测试编译与 vet 证据。Windows 运行时回归仍由 Windows 验收负责。
- 当前 Linux 宿主机存在 Noto CJK 字体，真实截图测试走字体加载路径。无字体运行只由候选文件缺失的单元测试覆盖，未在完全移除中文字体的发行版上运行。
- 未执行全仓 `go test -race ./...`。本负责人只运行了归属包的 race，完整 MCP、Attach、HTTP、TUI 集成与全仓 race 由协调者和其他负责人执行。
- 主动 `Close` 清理 shell 与已知前台进程组。主进程自然退出后不按回收的 PID/PGID 补发信号，以避免 ID 复用误杀。已脱离控制终端或自行建立新会话的后台进程不属于该清理范围，可能继续存活。
- 仅覆盖 `linux/amd64` 上的受支持内核与 `/proc/self/fd` 测试环境。未验证其他 Linux 架构、发行版、容器权限限制及 macOS。
