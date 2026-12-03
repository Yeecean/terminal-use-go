# P2 MCP PNG 截图与点击预览

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 3 节。

接入 `terminal_screenshot` 和 `terminal_click`。截图使用当前会话 VT 的分页 PNG；可返回 `image/png`，写入调用方指定路径，或在大于 2 MiB 时安全创建临时文件并返回服务端路径。点击默认预览，按会话串行边界校验坐标并生成带标记 PNG，未向 PTY 发送任何输入；显式 `preview:false` 才执行鼠标事件和稳定等待。

真实产品 exe 的 MCP 客户端完整解码截图、预览及写入含空格路径的 PNG；对比预览前后画面文本无变化，并检查预览图与原图不同。普通 Shell 执行点击正确返回工具错误。另用合成 PNG 验证 2 MiB 恰好内联、大于阈值写临时文件、显式文件及无效 PNG 拒绝。普通测试两轮、真实 exe 和测试进程启用 race 的测试、`go vet ./...` 通过。临时 overlay 移除预览标记后，同一产品测试报预览图未变化并退出 1。

当前已注册 12 个工具；批处理、完整交互回放、页间画面语义、TUI 实际鼠标、Attach 和 HTTP 尚待后续工作。图片文件位于运行服务的 Windows 主机，不自动传输超限文件；P1 的单张截图 200000 单元格上限继续适用。
