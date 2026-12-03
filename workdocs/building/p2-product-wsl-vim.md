# P2 产品 MCP 的 WSL 与 Vim 实机路径

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 3 节与 T04/T06。

通过真实 `terminal-use.exe` 和官方 stdio MCP 客户端创建 Windows PowerShell Session，进入本机 WSL Rocky Linux 的交互 Bash，用单独的 `terminal_type` 和 `terminal_wait` 按完整行验证 `p2-wsl-42`。启动真实 Vim，使用产品 `terminal_read` 确认备用屏幕，键入内容、按 Escape、退出并确认主屏恢复；随后退出 WSL，再通过同一个 Windows Session ID 计算并匹配 `p2-after-wsl-4`。

普通测试两轮以及产品 exe 和测试进程均启用 race 的测试通过，`go vet ./...` 通过。临时 overlay 将启动 Vim 替换为普通 echo 后，相同备用屏幕断言在 30 秒后失败、退出 1。该用例在缺 WSL 或 Vim 的环境明确 skip；它不证明原生 Linux 宿主支持，也不替代 SSH、另一台物理客户端或最终发布包测试。
