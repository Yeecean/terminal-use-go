# P0.3 核心依赖与实机验证

- 类型：Building
- 日期：2026-12-02
- 依据：[开发指令 P0.3](../plans/v1-development-instructions.md)；[P0 上游锁定记录](p0-upstream-lock-and-baseline.md)

## 结论

候选依赖 **xpty v0.1.4 + tuios.dev/vt v0.3.3 + tuios.dev/shot v0.2.1 + 官方 MCP Go SDK v1.9.0** 可以协同工作，`CGO_ENABLED=0` 构建通过。终端探针在 Windows 11（ConPTY + PowerShell）与 WSL2 RockyLinux 9.8（真实 PTY + bash）各 9 项全部通过，MCP 探针 5 项全部通过。

发现一个必须处理的问题：**xpty 的 `UnixPty.Start` 不建立控制终端**，导致 bash 失去作业控制。探针中已给出修复方式并验证有效，P1 必须采用。

macOS、原生 Linux 主机与 SSH 环境仍未验证，P0.3 尚未完整通过。

## 环境

| 项 | 值 |
| --- | --- |
| 宿主 | Windows 11 26200，AMD64 |
| Go | go1.27.3 windows/amd64 |
| Node（参考实现） | 24.16.0 |
| CGO | `CGO_ENABLED=0` |
| Linux 环境 | WSL2，RockyLinux 9.8，bash 5.1 |

## 依赖

| 依赖 | 版本 | 结果 |
| --- | --- | --- |
| `github.com/charmbracelet/x/xpty` | v0.1.4 | 可用；Unix 侧需自行设置控制终端 |
| `tuios.dev/vt` | v0.3.3 | 通过 |
| `tuios.dev/vt/snapshot` | v0.3.3（随 vt） | 通过 |
| `tuios.dev/shot` | v0.2.1 | 通过 |
| `github.com/modelcontextprotocol/go-sdk` | v1.9.0 | 通过 |

传递依赖包含 `charmbracelet/ultraviolet`（伪版本 `v0.0.0-20260812204455-68fa937c71be`）、`charmbracelet/x/ansi v0.11.8`、`go.mitchellh.com/libghostty`、`golang.org/x/image`。完整列表见 `tests/p0probe/go.sum`。

依赖放在独立模块 `tests/p0probe`，不污染将来产品根模块的 `go.mod`。

## 验证方法

```text
cd tests/p0probe
go build -o p0probe.exe . && ./p0probe.exe
go build -o mcpsmoke.exe ./mcpsmoke && ./mcpsmoke.exe
```

Linux 二进制交叉编译后在 WSL 内直接运行。

## 终端探针结果

| 检查 | Windows 11 | WSL2 RockyLinux 9.8 |
| --- | --- | --- |
| prompt-visible | PASS，PowerShell 提示符 | PASS，`bash-5.1$` |
| job-control | 不适用 | PASS，无 “no job control” 警告（修复后） |
| typed-output-visible | PASS | PASS |
| screenshot-png | PASS，49,765 字节 | PASS，47,471 字节 |
| screenshot-decodable | PASS | PASS |
| snapshot-replay | PASS，逐行一致 | PASS，逐行一致 |
| terminal-response | PASS，`ESC[2;9R` | PASS，`ESC[3;11R` |
| resize-pty-and-vt | PASS，100×20 | PASS，100×20 |
| close-pty | PASS | PASS |
| command-session-exit | PASS，`cmd /c exit 3` 得 3 | PASS，`sh -c "exit 3"` 得 3 |

截图渲染确认了 PowerShell 语法着色与 bash 提示符，说明颜色和字形取自同一 VT 状态，而非文本重排。

## MCP 探针结果（Windows，全部 PASS）

| 检查 | 观察到的结果 |
| --- | --- |
| client-connect | 内存传输连接成功 |
| tools-list | 返回注册的 1 个工具 |
| call-text | 文本内容正确返回 |
| call-image | PNG ImageContent，49,765 字节 |
| unknown-tool-errors | 未知工具返回错误 |

## 跨平台构建（仅编译）

`linux/amd64`、`darwin/arm64`、`windows/arm64` 在 `CGO_ENABLED=0` 下均编译通过。编译成功不等于平台验证。

## 必须处理的问题

**xpty `UnixPty.Start` 不设置 `SysProcAttr`**，只把 stdio 接到从端。实测 bash 启动时报 `cannot set terminal process group ... Inappropriate ioctl for device` 与 `no job control in this shell`，即子进程没有控制终端。影响：作业控制失效、Ctrl+C 的进程组语义不正确、`terminal_wait` 的 Unix 前台进程组判断（`TIOCGPGRP`）不可靠。

修复方式（已在 `tests/p0probe/start_unix.go` 验证）：

```text
slave := pty.(*xpty.UnixPty).Slave()
cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
cmd.Start()
```

修复后 bash 正常获得作业控制。P1 的 `terminal/spawn.go` 必须包含这段平台适配，并补作业控制与 `TIOCGPGRP` 的回归测试。

## 问题与风险

- **模块代理不稳定**：`proxy.golang.org` 对大依赖（`tuios.dev/vt`、`segmentio/encoding`）多次返回 `unexpected EOF`。按需改用 `GOPROXY=https://goproxy.cn,direct` 拉取；校验仍由 `go mod verify` 与校验和数据库保证，本机验证通过。未写入 `go env -w`。
- **探针等待逻辑**：最初以“输出静默 1.2 秒”判断就绪，在 shell 尚未启动时误判通过；改为按屏幕内容轮询后稳定。P1 的 `wait` 不能照搬静默判断。
- **未覆盖**：备用屏幕（TUI）、中文宽字符、软换行回读、macOS、原生 Linux 主机、SSH、WSL 嵌套会话实测。
- **库版本**：`tuios.dev/vt` 依赖 Ultraviolet 伪版本，升级 vt 会牵动整条依赖链，升级需重跑本探针。
