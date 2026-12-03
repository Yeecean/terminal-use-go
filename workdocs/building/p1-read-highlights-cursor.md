# P1 文本高亮范围与光标标记

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.Read` 对锁内复制的当前视口单元格计算有效背景色，参考上游以最常见背景为基准识别连续高亮，返回 1 基行列、文字、最多 20 个范围及省略数；非主背景超过 40% 时标记为密集而不列范围。历史页不把非当前视口的样式作为点击坐标。`ReadWindow.MarkedText` 在独立文字副本上按 UTF-16 光标偏移插入 `▌`，保留字符和对齐空格；隐藏光标时不显示标记。

测试覆盖反色中文宽字符的实际列范围、光标处于空格和 Unicode 字符前、隐藏光标、密集画面、20 条上限及历史页。无 CGO 相关测试两轮、`go vet ./...` 和 race 相关测试通过。算法参考上游 terminal-use `v0.2.1` 的 `src/emulator/highlights.ts` 和 `src/mcp/tools/shared.ts`，其 MIT 许可和版权需纳入最终第三方声明。

这些测试以直接输入 VT 的确定画面为主；真实 Vim 已验证进入和退出备用屏幕，但尚未对真实 TUI 的高亮内容逐格对照。
