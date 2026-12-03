# P1 高亮背景使用当前主题

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2 节。

高亮检测原先固定按 dark 色板解析单元格，因此在 light 主题里，一个恰好等于 dark 默认背景 `#1e1e1e` 的显式背景会被错误忽略。现在按终端创建时选定的主题解析有效背景，同样的单元格在 light 中是高亮，在 dark 中与默认背景相同、不是高亮。

两种主题的回归测试、完整色板测试、无 CGO 双轮、`go vet ./...` 和 race 相关测试通过。临时 overlay 恢复固定 dark 后，同一 light 主题断言失败并退出 1。
