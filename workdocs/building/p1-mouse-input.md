# P1 鼠标点击和滚动输入

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.Click` 校验 1 基视口坐标；预览分支只校验、不写 PTY，实际点击仅在 VT 启用鼠标跟踪时发送按下和释放。`Terminal.Scroll` 在鼠标跟踪模式发送滚轮事件，在备用屏幕且无鼠标跟踪时发送方向键，在普通屏幕拒绝；返回实际使用的方式。SGR 和传统 X10 序列复用已安装的 `github.com/charmbracelet/x/ansi`，传统坐标大于 95 时拒绝，避免错误编码。滚动次数限制 1–100。

真实 ConPTY 测试子进程分别启用 SGR、传统鼠标、无鼠标的备用屏幕和普通屏幕模式，逐字节验证点击、两次滚轮、方向键降级以及拒绝。预览、越界和拒绝操作后，子进程收到的字节仍与仅有实际动作的预期完全一致，覆盖零写入。另检查传统坐标上限和 SGR 大坐标。`CGO_ENABLED=0` 相关测试和 `go vet ./...`、`CGO_ENABLED=1` 相关 race 测试通过。

此处的预览分支只保证坐标校验和零写入；位置标记 PNG 将随截图能力实现。尚未以真实全屏 TUI 验证，输入后静默统计仍待实现。
