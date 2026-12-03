# P1 同步调整 ConPTY 与 VT 尺寸

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.Resize` 支持将 0 作为保留原维度，实际列数和行数各限制为 1–1000。持专用生命周期锁串行化 Resize 与 ConPTY 关闭；先调整真实 ConPTY，成功后调整 VT。PTY 操作失败时不修改 VT。关闭后返回 `ErrClosed`，越界输入不影响既有会话。

在同一个交互式 PowerShell 中读取真实 `[Console]::WindowWidth/WindowHeight`，核对 `80×24 → 100×20 → 100×25`；VT 尺寸与子进程一致。越界 Resize 后，原会话仍能报告 `100×25`。临时 overlay 分别跳过 ConPTY Resize 和 VT Resize，两个相同测试都失败并退出 1。还测试并发 Resize 与关闭，以及关闭后拒绝 Resize。

`CGO_ENABLED=0` 下该集成测试连续两轮通过，`go vet ./...` 通过；`CGO_ENABLED=1` 下相关生命周期和 Resize 竞态测试通过。后续仍需将最终尺寸纳入 P1 硬重置配置，并在完整会话管理中验收。
