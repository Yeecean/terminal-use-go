# P1 终端按键编码

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`Terminal.Press` 对照上游按键名、修饰键和 1–1000 次次数范围编码，经终端共享写入路径发送。支持 Enter、Tab、Escape、Backspace、Space、方向键、Home/End、编辑键、F1–F12、Ctrl/Alt 组合及上述键的 xterm 修饰参数。无修饰方向键依据 VT 的 DEC 1 模式选择 CSI 或 SS3；不支持的组合和普通字母键返回错误。

上游规则参考 terminal-use `v0.2.1`、提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68` 的 `src/pty/keys.ts`，该项目许可为 MIT；产品分发时需保留其版权和许可声明。

真实 ConPTY 子进程分别以普通和 Application Cursor 模式读取输入，逐字节核对 Enter、Ctrl+C、两次方向键、Shift+Tab 和 Ctrl+Shift+Left。临时 overlay 忽略 Application Cursor 模式时，子进程收到 CSI 而非预期 SS3，测试失败、退出 1。另有纯编码边界和无效组合测试。`CGO_ENABLED=0` 相关测试及 `go vet ./...`、`CGO_ENABLED=1` 相关 race 测试通过。

本步骤未覆盖鼠标事件、真实全屏 TUI 或输入后的静默统计；继续按 P1 指令验收。
