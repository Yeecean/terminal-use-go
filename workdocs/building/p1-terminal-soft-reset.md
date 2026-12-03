# P1 软重置终端画面

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 5 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.SoftReset` 在 VT 锁内建立同尺寸、同历史上限的新 VT，关闭旧 VT，从而清除旧屏幕、历史和跟踪模式；保持原 ConPTY 和进程，并发送回车刷新提示符。调用前已取消的 Context 不执行重置；已结束的终端拒绝软重置。

真实 PowerShell 测试设置变量和临时工作目录，记录原 PID，清屏后确认旧标记消失、PID 未变，再确认变量和目录仍然保留。已退出的 Command Session 拒绝软重置。`CGO_ENABLED=0` 下该测试两轮与 `go vet ./...` 通过；`CGO_ENABLED=1` 下软重置和 Resize race 测试通过。等待提示符刷新由调用者负责，后续 Session Manager 需协调重置、销毁和输入的顺序。
