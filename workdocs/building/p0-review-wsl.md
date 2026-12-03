# P0 复审整改：WSL 交互往返

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 5 节。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3、WSL Rocky Linux 9.8。

探针从 PowerShell 启动交互式 Bash，等待内层提示符后单独设置可辨识提示符、执行 `uname -s` 与算术生成标记，逐行匹配 `Linux` 和 `p0-wsl-42`。随后单独发送 `exit`，等待外层 PowerShell 的新提示符，再执行本地命令并逐行匹配 `after-wsl-4`。提示符准备、内层输出、退出恢复及本地输出任一失败都使检查失败。

正例经 Windows ConPTY 实机运行，`wsl-nested` 通过，探针退出 0。临时 Go overlay 使用同一断言路径省略内层命令时报告 `interactive WSL output missing` 并退出 1；省略 `exit` 时报告 `Windows prompt after exit missing` 并退出 1。

授权 SSH 交互验收仍受环境阻塞；现有 SSH 代码尚未改成交互流程，不能依据本次 WSL 结果标记通过。进程回收和其他复审项仍待整改。
