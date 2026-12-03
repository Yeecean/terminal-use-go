# P1 Windows 重绘后的软换行修复

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2、4 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3；对照 terminal-use v0.2.1 所用 `@xterm/headless`。

全量 race 首次运行中，`TestWaitPatternLiveAndCancelled` 超时，最终画面中目标行存在，分页结果却将命令、目标和提示符合并成一行。临时采集同一 ConPTY 原始输出并回放，发现 PowerShell 重绘先输出很长的空格，再移动光标并用显式换行覆盖：`tuios.dev/vt v0.3.3` 保留了两行原有软换行标志，而 xterm 对相同字节流清除了它们。该发现解释了 `p1-pattern-utf16-compatibility.md` 中记录的偶发超时；仅等待提示符并不能消除此问题。

仓库保存 `tuios.dev/vt v0.3.3` 的完整本地副本并在根模块 replace；保留其原 LICENSE、NOTICE、测试和版本记录。对照 Go 模块缓存的 256 个文件，只有 `cc.go` 改动：显式 LF、VT、FF 清除当前行过期的软换行标志，真实自动换行仍通过原路径记录。后续上游发布修复后应验证并移除本地替换；它增加了维护和发布许可核对成本。

以独立的短 VT 序列对照上游 xterm，真实软换行仍合并，回写后 `ABCdefgh`、`linemnop`、`q` 为三行；主屏与备用屏、LF/VT/FF 均有回归。临时 overlay 恢复原始 `cc.go` 后，同一测试失败、退出 1。修复后将 22 份原始 ConPTY 录制输入分别回放到 Go VT 和上游 xterm，屏幕行软换行标志无差异；这些是测试期间采集的本机样本，并非所有控制序列的穷举。

本地 VT 模块自身 `CGO_ENABLED=0 go test -count=1 ./...` 四个包通过。产品侧 pattern、Windows SSH 和 WSL/Vim 在并发包执行下 `-race -count=5` 通过。最初普通全量运行还曾因临时 SSH 服务已退出失败；重启服务、验证固定主机密钥后普通全量通过。修复后的最终全量复验另行记录。

本地模块替换后，`go mod tidy` 从根 `go.sum` 移除了不再由下载模块使用的 VT 哈希；原始模块哈希和提交保存在 `third_party/tuios-vt/OWNTERMINAL.md`。`go mod tidy -diff` 和 `go mod verify` 通过；后者不校验本地替换目录，本地副本以提交内容与前述逐文件比对保护来源。
