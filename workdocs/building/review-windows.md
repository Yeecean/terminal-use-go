# Windows 回归复审修复

- 类型：Building
- 日期：2026-12-19
- 复审范围：`5e5a6a6..1fd6438`
- 对应审计：[Windows 回归复审](../audits/review-windows.md)

## 关闭路径的 PTY 清理与错误顺序

七次提交在 `77df7be` 把原 Windows `Terminal.Close` 提取为共享 `Close` 与平台 `stopProcess`。基线在终止进程失败时仍会先记录 `terminate process` 错误，再无条件关闭 ConPTY；提取后的 `stopProcess` 在 `Kill` 返回未消解的错误时提前返回，跳过了 `closePTY`，使共享 `Close` 可能永久等待仍存活的进程。若只把 `closePTY` 移到返回错误之前，关闭 ConPTY 可能先唤醒 `waitLoop` 发布结果，造成终止错误晚于结果发布而丢失。

Windows 的 `stopProcess` 现恢复基线顺序。它保留原有 `os.ErrProcessDone`、`syscall.EINVAL` 与 `windows.ERROR_ACCESS_DENIED` 一秒等待语义，先通过 `recordStopErrorBeforeClose` 把终止错误写入 `Terminal`，再调用 `closePTY`，最后向共享 `Close` 返回 `nil` 以避免重复记录。`closePTY` 仍把自身错误保存在 `ptyErr` 中，由 `waitLoop` 合并进最终结果。

新增 `internal/terminal/process_stop_windows_test.go`，直接断言无错误时只关闭 PTY，有终止错误时必须按 `record,close` 顺序执行且错误包含 `terminate process:`。该测试和其他 Windows 测试文件一样只能编译为 Windows 测试二进制，本机 Linux 无法执行；它将在 Windows 宿主机上提供实际执行证据。

## 验证记录

- 环境：Linux amd64，Go 1.27.3；Windows 目标均为 `windows/amd64`、`CGO_ENABLED=0`。
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/tu-win-verify-OeHfeC/terminal-use.exe ./cmd/terminal-use`：退出 0。
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`：退出 0。
- 对 `cmd/terminal-use`、`internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal` 逐包执行 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o <临时路径> <包>`：五包全部退出 0；`internal/terminal` 测试二进制为 9.4M。
- `go test -race -count=1 ./internal/terminal ./internal/attach ./internal/mcp ./internal/session`：四包全部通过（5.029s、2.816s、1.700s、1.394s）。这些测试运行在 Linux 目标，不覆盖 `terminal_windows.go` 或 `process_stop_windows_test.go`。

## 限制

当前环境没有 Windows 真机、Wine 或 PowerShell，不能运行新建的 Windows 回归测试，也不能执行依赖真实 ConPTY 的既有 Windows 测试。`TestCloseReportsLiveAccessDenied` 仍需 Windows 上的访问拒绝注入覆盖才能实际执行。上述修复满足源码顺序与 Windows 交叉编译门禁，真实 Windows 行为仍待宿主验证。
