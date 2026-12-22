# Linux Attach 跨平台拆分

- 类型：Building
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 基线：`5e5a6a6`
- 计划：[原生 Linux 宿主适配](../plans/linux-native.md)
- 范围：`internal/attach/` 及其测试

## 实现摘要

帧协议、Hub 生命周期、客户端输入输出和屏幕/尺寸帧处理已移入平台无关文件，保持既有导出 API 不变：`Hub`、`NewHub`、`PipePath`、`ListenLocal`、`FindPipes`、`RunClient`、`Frame`、`ReadFrame`、`WriteFrame`、`ParseResize`。帧类型、长度和 `MaxPayload` 未修改。

Windows 保留 `go-winio` 命名管道、当前账户 DACL、控制台代码页和 VT 模式设置，以及原始控制台状态恢复顺序。Linux 新增 Unix Domain Socket 实现：

- 优先使用通过所有者与 `0700` 模式校验的 `$XDG_RUNTIME_DIR/terminal-use`，否则回退 `/tmp/terminal-use-<uid>`；缺失目录以 `0700` 创建，既有目录必须已经满足当前用户所有且权限为 `0700`，不会静默修改既有目录权限。
- socket 使用 `terminal-use-<pid>-<id>`，绑定后设置为 `0600`。关闭时仅在路径仍指向本监听器创建的 socket inode 且属于当前用户时删除，避免误删被替换的路径或其他文件。
- 监听绑定前检查已有路径：活动 socket 返回占用错误，当前用户创建且连接被拒绝的陈旧 socket 被清理，普通文件和其他用户文件保持不动。`FindPipes` 同样过滤会话 ID，并且只清理可确认属于当前用户的陈旧 socket。
- 服务端在 `Accept` 后通过 `unix.GetsockoptUcred` 校验 `SO_PEERCRED` UID，拒绝其他用户的连接；客户端在同一用户模式下校验后连接，并在建连后再次校验对端 UID。实现不使用 `unsafe`。
- 客户端在 Linux TTY 上进入 raw mode 并在正常脱离、错误和信号返回路径恢复；先注册 `SIGWINCH` 再读取一次初始尺寸，初始帧与后续变化判断共用该尺寸，信号与 Windows 轮询均统一在执行 `GetSize` 和发送逻辑前等待。Ctrl+] 继续发送 `Detach` 帧并关闭连接。
- 修复客户端读取结束时 `inputDone` 已收到无错误脱离结果却提前返回的问题；该路径现在统一输出 `[terminal-use] detached.`，并由真实 PTY 回归测试断言。
- Windows 的 resize 轮询行为、控制台恢复、命名管道发现和 ACL 保持不变；平台无关客户端仅通过小的平台钩子分流。

## 文件变更

- `internal/attach/frame.go`：由 `frame_windows.go` 改为通用帧协议。
- `internal/attach/frame_test.go`：帧分片、边界与 resize 解析测试改为通用测试。
- `internal/attach/server.go`：由 `server_windows.go` 提炼通用 Hub 和服务端帧循环。
- `internal/attach/client.go`：由 `client_windows.go` 提炼通用客户端循环与尺寸发送。
- `internal/attach/client_windows.go`：Windows 管道拨号、命名管道发现、控制台初始化和恢复。
- `internal/attach/listener_windows.go`：Windows `PipePath` 与命名管道 ACL 监听。
- `internal/attach/client_linux.go`：Unix socket 客户端校验、raw mode 与 `SIGWINCH`。
- `internal/attach/listener_linux.go`：Linux 私有目录、UDS 权限、inode 安全清理、peer UID 校验与路径发现。
- `internal/attach/listener_linux_test.go`：权限、当前用户 accept、清理、占用、普通文件保护、陈旧端点、发现过滤与 peer UID 策略测试。
- `internal/attach/client_linux_test.go`：真实 PTY 下的初始 resize、`SIGWINCH` 动态 resize、双向数据、Ctrl+] 脱离、detached 提示和 termios 恢复测试。
- `internal/attach/server_linux_test.go`：Hub 回放、交互、resize、hard reset 重连、单客户端脱离、会话销毁和 socket 清理集成测试。

## 验证记录

环境：Linux `amd64`，Go `1.27.3`，仓库已下载依赖。

| 验证 | 命令 | 结果 |
|---|---|---|
| 公共/Linux attach 单元与 PTY 测试（含 race） | `go test -race internal/attach/frame.go internal/attach/client.go internal/attach/listener_linux.go internal/attach/client_linux.go internal/attach/frame_test.go internal/attach/listener_linux_test.go internal/attach/client_linux_test.go` | PASS |
| 公共/Linux attach vet | `go vet internal/attach/frame.go internal/attach/client.go internal/attach/listener_linux.go internal/attach/client_linux.go internal/attach/frame_test.go internal/attach/listener_linux_test.go internal/attach/client_linux_test.go` | PASS |
| Linux attach 整包 race 测试（9 项，含 Hub 回放、交互、resize、hard reset、Ctrl+] 脱离提示、raw 恢复与清理） | `go test -race -v ./internal/attach` | PASS |
| Linux attach 整包 vet | `go vet ./internal/attach` | PASS |
| Windows attach 交叉测试编译 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/attach -o /tmp/terminal-use-attach-windows.test.exe` | PASS |
| Windows attach 交叉 vet | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/attach` | PASS |
| Windows 真机 attach | — | 未执行（当前为 Linux 宿主） |

## 待集成复验

- CLI 级 `attach <id> --socket`、重连以及服务退出清理烟测由统一协调复测；`cmd` 侧 `TestLinuxCLIStdioAndAttach` 保留 detached 输出断言。
- 未在第二个物理 Linux 用户下实测拒绝连接；当前已覆盖当前用户 `SO_PEERCRED` 成功路径及 UID 比较失败分支。
- 按要求未暂存、未提交，等待统一协调验证后提交。
