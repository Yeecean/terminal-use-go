# P1 截图色板逐色对照

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3，Node 24.16.0。

使用 Node 直接加载锁定上游 `df3a3d4531dbb63ece50ce534a5044bcca017c68` 的 `src/emulator/palette.ts`，将 `THEMES` 导出到 `tests/testdata/upstream/v0.2.1/themes.json`；这是参考源码配置，不是 MCP 响应。测试通过实际 VT 输入 256 种前景与背景颜色，从截图网格读取结果，对照四个上游主题各自的 16 色、默认前景、背景、光标，以及 xterm 颜色立方与灰阶，共检查 1024 个单元格。已有真实 PowerShell 中文、红色 PNG 解码测试一并复跑。

临时 overlay 将 dark 主题的第 1 色从 `#cd3131` 改为 `#cc3131` 后，同一色板测试报告第 1 色不符并退出 1。无 CGO 截图测试两轮、race 截图测试通过。真实 Vim 的逐色 PNG 对照和与上游 JetBrains Mono 的像素一致性未覆盖；系统中文字体仍为运行时回退。
