# P2 工具结果与上游提示对齐

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 3 节。

依据固定交互基准补齐 PowerShell Attach 提示、普通 Shell 的点击和滚轮错误文案、quiet 等待时长、pattern 的 JavaScript 样式显示，以及墓碑的退出信息和过期时间。长期等待的进度通知改为首个通知后至少间隔一秒、progress 逐次递增，对齐上游的限频行为；早期 `p2-mcp-wait.md` 所述 150ms 周期已被本记录更新。

真实产品 MCP 测试检查普通 Shell 的点击和滚轮错误；补充正则提示的标志和斜杠格式测试。产品 exe 和测试进程均启用 race 的测试及 `go vet ./...` 通过。临时 overlay 漏掉默认多行标志时，相同格式测试失败并退出 1。CLI 的执行路径与 PowerShell 引用形式按 Go exe 的 Windows 实际用法调整，因此不逐字保留上游 Node 启动命令。

仍需按完整样本的允许归一化规则逐项检查所有文本、图像画面与异常路径；本项不能作为所有 P2 行为完全一致的证明。
