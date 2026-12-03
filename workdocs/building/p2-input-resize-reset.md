# P2 按键、滚动、调整尺寸与重置工具

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 3 节。

在同一 stdio MCP 服务注册 `terminal_press`、`terminal_scroll`、`terminal_resize` 和 `terminal_reset`，输入 Schema 与 annotations 仍取锁定上游基准并由 SDK 校验。按键、滚轮和稳定等待在同一个 `Session.Use` 操作内；Resize 和重置调用 P1 Session Manager 已有串行接口，因此硬重置沿用已调整的配置。普通提示符下滚动返回工具错误。

真实 exe 的 MCP 场景校验九个工具的 Schema 和 annotations；在 PowerShell 中先不发送换行地输入计算命令，再用 `terminal_press` 发送 Enter，最终按独立输出行核对结果；非法按键和普通提示符滚动均返回工具错误。仅指定列数从 80×24 调到 90×24，软重置后变量仍为 39，硬重置仍为 90×24 且旧变量消失。产品 exe 普通测试两轮、真实产品和测试进程均启用 race 的测试以及 `go vet ./...` 通过。临时 overlay 忽略尺寸参数后，同一 MCP Resize 断言报保持 80×24，退出 1。

滚轮在跟踪模式和备用屏幕的具体字节已在 P1 实测；真实产品层 Vim/鼠标、完整命令会话重跑和其余工具仍需后续验证。
