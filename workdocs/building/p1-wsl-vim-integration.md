# P1 产品会话进入 WSL 与 Vim 实测

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 6 节 T04、T06、T07 核心路径。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3；本机 WSL Rocky Linux 9.8，Vim `/usr/bin/vim`。

根模块集成测试经 `internal/session.Manager` 创建 Windows PowerShell 会话，单独输入 `wsl.exe -e bash --noprofile --norc -i` 进入 WSL，等待 Bash 提示符后设置独立提示符，单独执行 `uname -s` 与算术计算，按完整输出行核对 `Linux` 和 `p1-wsl-42`。在同一 Bash 启动 `vim -Nu NONE -U NONE -n -i NONE`，确认真实 Vim 进入 VT 备用屏幕；经产品按键接口发送 Escape、输入 `:q!`，确认恢复主屏并回到 WSL 提示符。随后单独输入 `exit`，确认屏幕最后一个非空行恢复 Windows 提示符，再执行并核对 Windows 算术输出。

无 CGO 实机测试连续两次通过，竞态构建实际运行一次通过。临时 overlay 只省略 WSL 的 `exit`，同一测试在 WSL 提示符处等待 Windows 提示符超时，失败并退出 1；断言检查最后一个非空提示符，避免匹配进入 WSL 前的旧提示符。

测试缺少 `wsl.exe`、可用 Bash 或 Vim 时标记为 Go test 的 SKIP；不能把跳过视为通过。本次只覆盖本机 WSL 与 Vim，产品会话的授权 SSH 和两级 SSH 仍分别待对应验收。
