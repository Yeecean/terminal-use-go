# terminal-use-go V1 开发指令

开发按 P0 → P1 → P2 → P3 → P4 执行。当前只适配 Windows 宿主机；WSL 和 SSH 仅作为从 Windows 会话启动的普通终端程序，原生 Linux/macOS 不在开发或验收范围。产品范围、模块边界和 T01–T17 验收项以工程规划书为准。每项独立工作完成并验证后提交，提交正文写明工作摘要和对应文档的仓库相对路径。计划和技术决策写入 `workdocs/plans/`，实施结果写入 `workdocs/building/`，验收证据写入 `workdocs/audits/`。 [工程规划书](../../terminal-use-go-v1-plan.md) · [RULE.md](../../RULE.md)

## P0 锁定上游与验证依赖

Windows P0 已验收，验收记录包含整改后的构建、实测及失败对照。 [P0 最终验收](../audits/p0-windows-exit-verification.md) · [P0 复审整改指令](p0-windows-review-fixes.md) · [P0 原指令](p0-windows-remediation.md)

### P0.1 核对上游 0.2.1

1. 在当前仓库之外获取规划书指定的上游源码。先查询版本标签，确认标签是否存在，再用 `git rev-parse '<标签>^{commit}'` 得到提交 SHA。检出该 SHA，核对 `package.json` 版本、许可证和工具注册入口。运行参考实现时使用该提交的锁文件、运行时要求及构建方式。
2. 标签缺失或版本不符时，检查同一上游的发布记录及版本文件历史。只有发布记录、发布产物来源或源码历史能将 0.2.1 对应到明确提交时，才采用该 SHA。无法可靠对应时记录已查证的差异和候选提交，将版本锁定标记为 `BLOCKED`，继续可独立完成的依赖试验。
3. 在 P0 工作记录中保存上游 URL、版本、SHA、许可证位置、工具注册入口、实际构建和启动命令。后续基准文件均注明同一 SHA。

查询标签可用以下命令。输出为空时继续第 2 步。

```text
git ls-remote --tags --refs https://github.com/computer-agent-labs/terminal-use.git refs/tags/v0.2.1 refs/tags/0.2.1
```

### P0.2 建立兼容性基准

1. 启动固定版本的 stdio MCP 服务，用客户端完成 MCP 初始化，再调用 `tools/list`。保存上游返回的完整 `tools` 数组，逐项核对规划书所列的 13 个工具。补录源码中定义但 Schema 未体现的默认值、边界、结果和错误语义。重点记录 `content`、`structuredContent`、工具错误与协议错误的区别。
2. 采集可重复调用序列。至少覆盖 Shell 的创建、输入、等待、读取、销毁，Command Session 的退出与硬重置，批处理的执行顺序与失败行为，错误 `sessionId` 和参数边界。固化请求及预期响应，明确允许归一化的动态字段，如 PID、时间戳、绝对路径和会话 ID。截图以内容类型、PNG 有效性和画面语义作断言。
3. 从同一提交的源码及测试补全 CLI 选项、Attach 帧类型与字节序、初始快照和实时切换、默认 Resize 与 Detach 键，以及会话失活、回收周期和记录保留策略。待确认的候选默认值不得写入 Go 实现。将执行配置、已观察行为和仍待补测的场景写入 P0 记录，供 P1 和 P2 引用。
4. 将后续自动对照用的样本放在 `tests/testdata/upstream/`，记录来源、采集命令和归一化规则。仅使用合成输入及授权测试环境，样本中去除凭据和个人路径。

### P0.3 验证 Go 依赖与实机行为

1. 用最小验证程序串起 xpty、VT、snapshot 和 shot。以规划书的候选版本起步，记录 `go version` 和 `go list -m all` 的结果，核对 VT、shot、ANSI 与 Ultraviolet 的传递依赖。用官方 Go MCP SDK 做本地 stdio 冒烟测试，验证初始化、工具列表和代表性文本、图像结果。
2. 在真实终端会话中按下表逐项验证。每项记录平台与架构、Go 和依赖版本、复现命令、实际结果及 `PASS`、`FAIL` 或 `BLOCKED`。缺少环境时记录缺少的宿主或测试服务。

| 验证项 | 需要观察到的结果 |
| --- | --- |
| PTY 生命周期 | 交互式 Shell 可读写，指定命令可退出并返回确定的退出码，退出后仍可读最终帧。主动关闭会话后进程和终端资源释放。 |
| 尺寸与交互 | Resize 同步到 PTY 和 VT。交互程序接收到输入与新尺寸，能进入并退出备用屏幕。 |
| VT 状态与应答 | 中文、宽字符、软换行、历史和光标位置正确。PTY 程序发出终端查询后能收到 VT 生成的应答。 |
| 截图和回放 | 从同一 VT 状态读取文字、生成可解码的 PNG 并采集快照。将快照回放到干净终端后核对屏幕、光标、历史和终端模式。 |
| 宿主与嵌套环境 | Windows 原生 ConPTY 验证 PowerShell、CMD 和 Resize。从 Windows 会话进入并退出 WSL，在授权 SSH 测试环境中验证连接、交互和退出。不要求原生 Linux/macOS。 |
| 构建与分发 | 记录 `CGO_ENABLED=0` 的构建结果，核对直接依赖、传递依赖和字体资产的分发许可。若无 CGO 构建失败，记录原因和可行替代方案。 |

3. 候选库遇到不兼容时，保留最小复现、版本和失败输出。优先验证兼容版本或规划书列出的替代库，并对替换项重复对应测试。将已验证的依赖版本写入 `go.mod` 和 `go.sum`，注明任何尚未完成的 Windows 场景验证。
4. 按[近期 P0 复审](../audits/p0-recent-work-review.md)整改探针：消除 VT 并发读写竞争，`go run -race .` 不得报告数据竞争；输出、Resize、终端应答、快照和资源回收检查必须覆盖表中要求，不能只匹配输入回显或检查 Go 侧状态。

进入 P1 前，确认已取得固定上游 SHA、可复现的 Windows 兼容基准，以及核心依赖组合在 Windows 实机通过复审整改后的验证记录。还需取得 Go 版 Windows → WSL 和授权 SSH 路径证据；原生 Linux/macOS 不再是 P0 门禁。

## P1 终端核心与会话

从现有 Windows ConPTY 启动适配继续，按分步指令实施和复验。 [P1 Windows 终端核心开发指令](p1-windows-terminal-core.md)

1. 在 `internal/terminal/` 实现两类会话的启动及生命周期。按 P0 基准处理默认 Shell、参数与引号、`cwd`、`env`、`login`。Command Session 通过对应 Shell 的命令模式执行。覆盖正常退出、启动失败、硬重置和服务关闭，确认退出后的最终输出已排空并保存。
2. 落实双向数据流。PTY 输出更新 VT，VT 查询应答写回 PTY，屏幕读取、快照和 PNG 使用同一 VT 状态。按终端模式处理按键、粘贴、鼠标，Resize 同步 PTY 和 VT。用同一组含中文、颜色和备用屏幕的输入核对文字与截图。
3. 在 `internal/session/` 管理注册、退出状态、重置、销毁和资源回收。同会话操作串行、不同会话可并行。PTY 输出处理须能在等待期间持续推进。测试请求取消后仍可读取活跃会话，以及销毁、硬重置和关闭没有遗留进程或阻塞。
4. 按基准实现 `command`、`pattern`、`quiet` 三类等待。Command Session 使用实际进程退出状态，Windows 交互 Shell 按基准使用 2 秒静默降级，嵌套终端保留相应限制和提示。验证超时、取消、多行及标志位匹配和持续输出时的静默计时。
5. 限制活跃会话数、屏幕尺寸、历史长度及终端输出大小。沿用 P0 核实的上游限额，记录额外限额的取值依据。测试超限时返回明确错误且现有会话仍可使用。

进入 P2 前，跑通核心集成测试，并在已有实机完成代表性 CLI 和 TUI 测试。交付 Shell 与 Command Session 的退出、重置、关闭，以及输入、屏幕、截图和等待的测试证据。验收时查阅 T02–T11、T13、T15 中涉及核心的用例。

## P2 原版 MCP 工具、Attach 与 Skill

P1 工作报告已记录可接入的终端核心。下一轮按 P2、P3、P4 连续开发，目标是交付包含 stdio、Attach、认证 HTTP 和 Skill 的 Windows 发布包。 [P1 工作报告](../building/p1-windows-terminal-core-work-report.md) · [Windows V1 成品开发计划](p2-p4-windows-v1-delivery.md)

1. 在 `internal/mcp/tools/` 按固定基准注册 13 个工具。先用 `tools/list` 对照名称、参数、默认值、枚举和约束，再用相同请求序列比较原版与 Go 版的结果和错误。批处理复用各操作的内部实现，并测试它能依序完成且不会因重复取锁卡死。
2. 在 `internal/attach/` 实现 Windows Named Pipe、快照回放与实时双向传输。按基准复用帧协议和 CLI 行为，Named Pipe 使用当前授权用户 ACL。限制每个客户端的输出队列，测试回放期间新输出完整且仅出现一次，慢客户端超限时 PTY 继续处理输出，多客户端按确定顺序提交输入与 Resize，Detach 或断连后恢复终端模式。
3. 从 CLI 入口验证 `terminal-use` 默认进入 stdio，并验证 `attach` 和 `skills-dir`。适配原版 Skill 的安装与示例，按来源保留版权和许可证。用干净环境按 Skill 走通创建、交互和 Attach。

进入 P3 前，确认 13 个工具的 Schema 和行为对照、Attach 和 CLI 用例均通过。记录并修复查出的兼容差异。验收复用 T01–T13 和 T17 中涉及本地客户端的用例。

## P3 认证后的远程 Streamable HTTP

1. 在 `internal/mcp/transport.go` 接入官方 SDK 的 Streamable HTTP handler，复用 stdio 的工具与 Session Manager。按规划支持 `--transport http` 和 `--listen`，默认回环监听，采用规划书建议的 `/mcp` 端点。通过测试核对 HTTP 与 stdio 的工具清单及响应一致。
2. 为所有 MCP 请求和相关流启用认证，验证缺少认证配置时服务拒绝启动或拒绝全部请求。覆盖认证缺失、无效凭据、有效凭据、Host 和 Origin 校验以及请求体超限。使用外部认证代理时，确认客户端无法直连绕过代理。远程访问须使用 HTTPS 或受控加密网络。
3. 验证客户端取消工具请求或中断 HTTP 连接后，已创建的终端仍存活。授权客户端重新建立 MCP 连接后能读回同一终端状态。验证服务关闭时清理资源，日志只保留规划要求的元数据，不记录凭据、环境变量或完整终端输出。

进入 P4 前，跑通 T14 及关联的资源回收、限额和客户端用例。完成认证验收后才允许远程暴露服务。

## P4 整体验收与交付

1. 在 Windows 实机按规划书的 T01–T17 逐项记录证据。记录 Windows 版本、架构、Go 与依赖版本、命令、结果和失败日志。对缺少的 Windows 测试环境标记 `BLOCKED`，竞态检测仅在 toolchain 支持时运行。如需修复，复跑对应受影响的验收项。
2. 在仓库根目录执行规划书中的检查。记录 Windows 版本、架构、Go 与依赖版本及实机结果；Linux/macOS 不执行构建或支持性验收。

```text
go test ./...
go vet ./...
go test -race ./...
go build ./cmd/terminal-use
```

3. 交付源码、锁定的依赖、许可证与第三方声明、二进制、README、Skill、测试及验收记录。用干净环境按 README 验证 stdio、受保护的 HTTP 接入和本地 Attach，再将实测结果写入 Audit 文档。
