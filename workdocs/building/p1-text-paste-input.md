# P1 文本和括号粘贴输入

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

`TypeText` 将 CRLF 和 LF 规范为 Enter 的 CR，经过同一串行 PTY 写入路径。`Paste` 读取当前 VT 的 DEC 2004 模式，清除正文中的粘贴结束标记；模式开启时整体包装括号粘贴标记，否则以普通文本发送并通过返回值告知调用方降级。写入的请求 Context 不会关闭会话。

在真实 ConPTY 中启动测试子进程，设置原始控制台输入，分别启用和不启用括号粘贴，逐字节核对多行正文、去除注入结束标记及两侧包装。还用 PowerShell 验证 LF 确实作为 Enter 执行输入。临时 overlay 不清理正文里的结束标记时，两种真实子进程均收到错误字节、测试退出 1。`CGO_ENABLED=0` 的相关测试和 `go vet ./...`、`CGO_ENABLED=1` 的相关 race 测试通过。

按键、鼠标、输入后的静默统计和对应默认时限尚未由此步骤覆盖。
