# Windows P0 整改完成与 P1 启动工作报告

- 类型 Building
- 环境 Windows 11 build 26200、amd64、Go `go1.27.3`

**Windows P0 已通过，P1 已开始。** `7547c5f` 完成最后五项探针整改，`724cdc0` 记录 P0 验收和交接。普通终端探针在 56 字符和 139 字符的路径各通过 17 项，竞态版通过 17 项，三次均为 0 项 `BLOCKED`。真实 MCP stdio 的 11 项检查通过。句柄保留、错误或缺失 VT 回复、未知 SSH 主机和蓝色截图的失败对照均按预期退出 `1`。 [P0 实施记录](p0-final-probe-fixes.md) · [P0 验收](../audits/p0-windows-exit-verification.md)

## P1 首项实现

在仓库根目录建立 `terminal-use-go` Go 模块，在 `internal/terminal` 增加 Windows ConPTY 启动入口 `StartProcess`。入口接收调用方明确构造的 `exec.Cmd`，对终端尺寸采用原版 `terminal_create` 的 `1–1000` 边界，向子进程传递参数、工作目录和环境。Windows 启动释放 `Spawn` 返回的原始进程句柄。取得 Go 进程对象失败时尝试终止并回收子进程，再关闭 ConPTY。启动成功后由调用方读取输出、使用 `xpty.WaitProcess` 等待真实退出并关闭终端。 [启动实现](../../internal/terminal/spawn_windows.go) · [上游 Schema](../../tests/testdata/upstream/v0.2.1/tools-list.json)

产品根模块沿用 P0 已验证的 xpty `v0.1.4`、conpty `v0.2.0` 和 x/sys `v0.47.0`。P0 探针保持独立 Go 模块，两个模块分别执行测试。 [根模块](../../go.mod) · [P0 探针模块](../../tests/p0probe/go.mod)

## P1 实测

- 实际通过 ConPTY 运行 CMD 和 PowerShell 的命令模式。两者都输出测试环境变量和传入的含空格目录，进程退出码为 `3`。测试关闭后，输出读取协程正常返回。
- 使用无效工作目录时返回启动错误，调用方拿不到可用 ConPTY 或子进程。未注入 `os.FindProcess` 和 `CloseHandle` 的系统调用异常。
- 根目录执行 `go mod verify`、`go vet ./...` 和 `go mod tidy -diff` 均通过。在 `CGO_ENABLED=0` 下，`go test -count=3 -v ./...` 的三轮实机测试和 `go build ./...` 通过。在 `CGO_ENABLED=1` 下，`go test -race -count=1 ./...` 通过，无竞态报告。 [Windows 启动测试](../../internal/terminal/spawn_windows_test.go)

P1 后续范围包括 Shell 和 Command Session 的完整生命周期、VT 双向数据流、最终画面保留、等待与会话管理。P0 的 SSH 实测范围是授权回环测试服务，远程网络及两级嵌套按 T07 验收。此前一次 `148→151` 的总句柄数波动仍无归因，P0 最终复验按会话逐轮核对了目标进程和四个 ConPTY 管道端点。 [P1 开发指令](../plans/v1-development-instructions.md#p1-终端核心与会话)
