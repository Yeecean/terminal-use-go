# P2 首个可执行入口与 stdio 基础工具

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 2 节。
- 环境：Windows 11 amd64，Go 1.27.3。官方 MCP Go SDK 固定 `v1.9.0`。

增加 `cmd/terminal-use`，默认以 stdio 提供 MCP，支持基础 Shell、工作目录、尺寸、历史、login、帮助和版本参数；参数错误写 stderr。客户端 EOF 或退出信号结束服务并关闭进程级 Session Manager。首批注册 create/list/type/read/destroy 五个工具；工具 Schema 和 annotations 取自锁定的上游采集文件，SDK 按 Schema 校验输入。采集中的替换字符用于说明文字时还原为破折号；后续注册时仍需继续对照完整工具表。Shell 就绪按上游的输出静默与非空屏幕规则等待，工具输入和稳定等待处于同一个 `Session.Use` 边界。读取与等待通过 `View`，系统回收的 Shell 通过 `Prepare` 复活并返回重发通知。

真实产品 exe 通过官方 SDK 客户端执行 initialize、列表、create、两次独立 type、read、destroy。PowerShell 的两个请求分别设置变量并计算 `p2-result-42`，测试按整行检查实际输出；含空格的工作目录以 Shell 内输出核对。另测 CMD 跨请求变量、CLI 尺寸默认值、非法参数与工具/协议错误、显式零等待、取消后会话可继续读取，以及在客户端关闭 stdio 后以持有的 Windows 进程句柄确认活跃 Shell 退出。测试对照五个工具的完整 `inputSchema` 和 `annotations`。

同一真实 exe 用例普通运行多次通过；以 `P2_TEST_RACE_EXE=1` 构建带 race 检测的产品 exe，同时对测试进程运行 race，均通过。临时 overlay 丢弃所有 type 输入后，同一 computed-result 断言失败并退出 1。根模块 `go mod verify`、`go mod tidy -diff`、`go vet ./...`、`CGO_ENABLED=0 go test -count=1 ./...` 和构建通过。完整根测试时未配置 `P1_SSH_*`，相关授权 SSH 用例按测试设计跳过；本阶段没有第二台授权客户端的凭据或已确认目标，单层/两级 SSH 和第二台设备验收仍为 BLOCKED，继续不依赖这些条件的开发。

当前只交付五个工具及 stdio 基础能力，结果文本仍有与上游的格式差异；Attach 命令不会提前虚报。其余八个工具、完整兼容场景、Attach/Skill、认证 HTTP 与发布包尚未完成。MCP Schema 描述取自 Computer Agent Labs 的 MIT 许可项目，分发前须纳入第三方版权和许可声明。
