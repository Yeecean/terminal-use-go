# P1 屏幕 pattern 等待

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 4 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3，Node 24.16.0。

`Terminal.WaitPattern` 在当前视口及其前方最多 200 行历史中匹配，最多读取 1000 行；已有文字可立即匹配，输出事件触发重新读取，进程退出时再检查排空后的最终画面。请求取消只结束本次等待。前导 `(?i)`、`(?m)`、`(?s)`、`(?u)` 作为标志处理，默认多行锚点；非法模式返回错误。

事先对比 Node 与 Go 标准 `regexp`：JavaScript 可匹配前瞻 `(?=foo)foo` 和反向引用 `^(.)\1$`，Go 标准库均拒绝。为支持这些常见模式，引入 `github.com/dlclark/regexp2 v1.11.5` 的 ECMAScript 模式，许可证为 MIT、版权 Doug Clark，随产品分发时应保留其许可声明。其回溯匹配不保证线性时间，本实现将单次匹配限制为约 100ms，超时返回错误；这是一项区别于上游的额外限制。

兼容性尚不完整：实测 Node 对非 `u` 模式 `^.$` 不匹配一个 emoji（按 UTF-16 两个码元），`regexp2` 则匹配（按 Go rune）。不能宣称完全兼容 JavaScript RegExp；后续兼容验收需处理这一差异及其他尚未覆盖的语法和 Unicode 情况。

测试覆盖已有及延迟输出、前瞻和反向引用、`i/s/u` 标志、多行锚点、非法模式、历史 200 行窗口内外、截止后同一会话继续交互，以及灾难性回溯超时。一次早期延迟匹配运行超时，增加诊断后连续四次复跑通过；随后无 CGO 双轮和 race 运行通过，原因尚未确定。`go mod verify`、`go vet ./...` 通过。工具层的 pattern 优先级、默认与最大请求超时仍由后续 P1/P2 集成完成。
