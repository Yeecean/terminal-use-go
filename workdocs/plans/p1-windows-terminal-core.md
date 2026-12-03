# P1 Windows 终端核心开发指令

以 `6f34c65` 为实施起点。根 Go 模块和 `internal/terminal.StartProcess` 已可通过 ConPTY 启动 Windows 进程，传入工作目录和环境，并取到真实退出码。先把这条能力接成完整的 **启动 → 读写 → 退出 → 排空输出 → 保留最终画面** 链路，再实现读取与截图、输入、等待和会话管理。交付由 Windows 产品根模块中的集成测试直接验证。 [P1 启动报告](../building/p1-windows-start-report.md) · [P0 验收](../audits/p0-windows-exit-verification.md) · [工程规划书](../../terminal-use-go-v1-plan.md)

兼容基准为上游 `v0.2.1` 提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68`。产品的 PTY 在 Windows 原生 ConPTY 上运行，WSL 和 SSH 从同一 Windows 会话启动。P2 负责 13 个 MCP 工具的协议层、CLI、Named Pipe Attach 和 Skill，P3 负责认证后的 HTTP。P1 向这些阶段提供可测的终端和会话接口。 [上游基准与样本](../../tests/testdata/upstream/README.md) · [Windows 范围](windows-only-scope.md) · [V1 开发指令](v1-development-instructions.md)

## 1. 接管 ConPTY 生命周期与 VT 双向数据流

**优先交付一个可直接测试的终端实例。** 在 `internal/terminal/` 复用 `StartProcess`，把启动配置、PTY 读写、VT 和退出结果接入同一实例。根 `go.mod`、`go.sum` 沿用 P0 验证的 `xpty v0.1.4`、`conpty v0.2.0`、`x/sys v0.47.0`，使用 VT 和截图功能时分别引入 `tuios.dev/vt v0.3.3`、`tuios.dev/shot v0.2.1`，核对实际模块清单。 [现有启动实现](../../internal/terminal/spawn_windows.go) · [根模块](../../go.mod) · [P0 探针依赖](../../tests/p0probe/go.mod)

1. 区分交互 Shell 和指定 `command` 的 Command Session。默认交互 Shell 使用 `powershell.exe -NoLogo`。Command Session 通过 Shell 的命令模式执行整段命令。PowerShell 按上游包装 `-Command` 来保留本机程序的 `$LASTEXITCODE`，CMD 使用 `/d /s /c`。按可执行文件名识别 PowerShell、`pwsh` 和 CMD。默认 `cwd` 为服务进程工作目录，`env` 覆盖继承环境且只影响子进程。PowerShell 和 CMD 中的 `login` 按上游为无操作。测试绝对路径、含空格路径、引号、管道和重定向。 [上游启动逻辑](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/pty/spawn.ts)
2. PTY 读取循环持续将字节交给同一个 VT。在 VT 同步边界内采集 `TakeResponses()`，随后让应答和用户输入经过同一个串行写入路径。阻塞的 PTY 读取、写入、进程等待和 PNG 编码都放在 VT 锁外。读循环必须能在写入或请求等待期间继续处理输出。处理短写和读写错误，收尾时解除阻塞并回收相关 goroutine。用 P0 的 XTVERSION 正例和丢写回对照验证查询、生成、写入以及子进程收到的帧。 [P0 数据流实现](../../tests/p0probe/term.go) · [应答链路实测](../building/p0-query-xtversion.md)
3. 每个已启动的进程只调用一次 `xpty.WaitProcess`，以终端实例的生命周期承载等待。同步发布真实进程状态，区分非零退出码与启动、I/O 或回收失败。正常退出时保留读取管道，直到末批输出已进入 VT，再发布可读取的最终画面和完成结果。检查退出与关闭的先后顺序，尤其验证 `ConPTY.Close` 对读取端的影响。用真实末行和读循环结束作为证据。
4. 主动关闭时保持输出泵可推进，完成子进程终止与等待、PTY 关闭和读写循环结束。重复关闭应返回稳定结果，启动失败只清理实际取得的资源。调用方 Context 取消只结束当次操作，进程继续由会话管理。复用 P0 的按会话句柄验证思路，逐轮检查本次子进程和四个管道端点，进程总句柄数只作诊断。 [P0 回收复验](../building/p0-final-probe-fixes.md) · [上游会话退出流程](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/session/TerminalSession.ts)

通过条件包括在同一个 PowerShell 中两次操作保留变量和目录，CMD 和 PowerShell 能执行含空格的命令参数。另让默认 PowerShell 启动 `cmd.exe /d /c exit 3`，检查包装层传回 `3`。让测试子进程连续输出超过单个读取块的数据并立即退出，断言最终画面的末行与退出码。无效目录、启动后立即退出、重复关闭、等待取消和保留一个句柄的对照均按预期处理。成功执行的标记用运算或变量生成，按整行判断，避免匹配输入回显。

## 2. 实现 Resize、分页读取、快照与 PNG

在 `internal/terminal/` 实现屏幕读取与截图，复用锁内捕获的单元格、光标、软换行、历史及终端模式。返回独立数据，后台输出可以继续解析。锁内只复制所需窗口和状态，锁外做文本拼接及 PNG 编码。 [原版交互样本](../../tests/testdata/upstream/v0.2.1/probe-interactive.json) · [上游会话读取逻辑](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/session/TerminalSession.ts)

1. 默认尺寸 `120×30`，列和行各允许 `1–1000`，历史默认 `5000` 行，允许 `100–50000` 行。Resize 省略某一维时保留原值。和读写、关闭协调 Resize 顺序，成功后 ConPTY、VT 和用于后续重置的配置尺寸一致。失败时返回错误并保持可解释的状态。验证同一子进程报告 `80×24 → 100×20`，并验证只改一维及越界输入。 [工具参数基准](../../tests/testdata/upstream/v0.2.1/tools-list.json)
2. `read` 使用历史加当前视口的连续行号，从底部按 `rows` 取页。`page=0` 为最新一页，越过顶部时钳制，`rows` 默认为当前高度且最多 `1000`。遵循上游窗口和尾部空行处理。按软换行标志拼接当前页内的行段，保留连接所需空格。用单元格宽度处理中文和组合字符。可见光标在所属页按原版规则标记，反色或有背景色的高亮返回实际行列范围。验证两页不同的编号内容、越界页、空页、切换备用屏幕和软换行开关。
3. 使用 `snapshot.Capture` 采集所需历史和模式，回放到独立 VT 校验屏幕单元格、历史内容和顺序、光标及明确启用的模式。为 PNG 使用同一 VT 状态和窗口选择规则，截图历史页按当前视口大小分页。默认主题 `dark`，保留 `light`、`solarized-dark` 和 `solarized-light` 的配置，按上游色板验证颜色。复用 `shot` 渲染，按 P0 的同一网格和 Frame 检查 CJK 系统字体回退、前景色、光标和高亮位置。测试以 `png.Decode` 完整解码并确认画面语义。 [截图与字体证据](../building/p0-review-cjk-png.md) · [上游截图调用](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/mcp/tools/screenshot.ts)

## 3. 实现模式感知输入及输出稳定等待

在 `internal/terminal/input.go` 把文本、键名和鼠标动作送入第 1 节的串行写入路径。根据 VT 当时记录的模式编码，优先复用已锁定 VT、ANSI 和键鼠能力。 [上游输入实现](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/session/TerminalSession.ts#L301-L399) · [Windows 交互实测](../building/p0.2-interactive-and-attach.md)

- 普通文本把 CRLF 或 LF 变为 Enter 对应的 CR，单行无换行时保留在提示符。粘贴模式按上游清理正文中的粘贴结束标记，开启 bracketed paste 时整体包装。普通模式降级为文本输入并返回降级信息，明确其中的换行会触发 Enter。测试有无 bracketed paste 及多行输入。
- 对照 `terminal_press` 的键名、修饰键与 `count` 边界，覆盖 Enter、Ctrl+C、方向键、Shift+Tab 和一个组合键。验证 Application Cursor 切换后的方向键。用实际子进程接收按键后的结果确认，兼顾普通控制台与备用屏幕。
- 点击和滚动坐标按可见视口的 1 基行列解释，核对当前尺寸。预览从同一画面渲染位置标记。实际点击只有启用鼠标跟踪时才发送按下和释放。滚动优先发送鼠标滚轮事件，备用屏幕且无跟踪时发方向键，普通提示符按上游返回错误。预览和拒绝场景须验证零写入。
- 启动输入操作的等待时同步观察输出，默认静默窗口 `200ms`、最大等待 `5000ms`，硬上限 `10000ms`。记录实际收到的字节与超时结果，共用等待机制。让测试程序分两批输出，确认第二批重新开始静默计时，同时验证无输出、持续输出和取消。

## 4. 实现 `command`、`pattern`、`quiet` 等待

在 `internal/terminal/wait.go` 基于输出活动、退出完成及请求 Context 实现。每次请求有独立截止时间，默认 `30000ms`、最大 `600000ms`。允许 `timeoutMs=0` 时检查一次条件。条件已满足时可立即返回。超时返回明确状态与可读画面，取消后释放本次等待资源，同一会话仍可继续使用。

| 等待模式 | 实现与验证 |
| --- | --- |
| `command`，Command Session | 等待真实退出和最终画面就绪，返回实际退出码。用先静默再输出并以 `3` 退出的命令验证。 |
| `command`，交互 Shell | Windows 使用 `max(quietMs, 2000ms)` 连续静默推测，返回降级标志供 P2 保留原版提示。测试超过两秒才产出结果的命令，确认静默结果只说明输出状态。WSL、SSH 和 REPL 的内层状态以 `pattern` 或 `quiet` 观察。 |
| `pattern` | 有 `pattern` 时优先匹配。视口加上前方最多 `200` 行历史，总读取最多 `1000` 行。按原版文本读取规则处理软换行及尾部空格，再用 `\n` 拼接。默认多行锚点，核对上游前导 `(?i)`、`(?s)`、`(?u)` 等标志和非法模式的错误。先对照标准库正则的差异，确认需要时再选兼容实现。覆盖已有文本、延迟输出、多行、历史窗口边缘、无效模式和超时。 |
| `quiet` | 默认 `1000ms`。静默起点为请求开始，每批实际 PTY 输出更新时间。覆盖无输出、跨多个批次、持续输出到超时、`quietMs=0` 和取消。 |

等待用例同时运行画面读取，确认 PTY 解析在整段等待期间仍能推进。测试按主机条件选择有容差的时间界限，使用进程或输出事件确定顺序。 [上游等待实现](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/mcp/tools/wait.ts) · [上游正则编译](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/mcp/tools/shared.ts#L207-L220)

## 5. 接入 Session Manager、重置与限额

在 `internal/session/` 负责 ID、配置、查找、活动时间、退出结果与生命周期调度，每个会话拥有自己的 `terminal` 实例。序列化同一会话的输入、Resize、重置和销毁，不同会话可并行。管理器锁只保护登记状态，进程 I/O、等待和清理在锁外进行。用并发创建、查找与关闭检查名额和状态的一致性。 [上游管理器](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/mcp/McpContext.ts)

1. Command Session 退出后保留最终画面和退出状态。确认退出后拒绝输入，只有显式硬重置才重跑原命令。交互 Shell 退出则保存原因和最终画面，需要使用它的下一次操作按原版在同一 ID 下重建，并告知触发操作需要重发。显式销毁后删除登记和回收记录，访问该 ID 应报未知会话。核对上游的 `worksAfterExit` 和取用路径，P2 复用这些状态来生成工具响应。
2. 软重置清除 VT 屏幕、历史和跟踪模式，保持原进程与进程内状态，按上游行为发送回车刷新提示符。用干净提示符测试，并通过原 PID、目录和变量核对状态保留。已退出的 Command Session 收到软重置请求时，返回可用硬重置的提示。硬重置处理 `cols`、`rows`、`shell`、`cwd` 覆盖并保留其余有效配置，更换进程和 VT，旧实例的输出或退出通知不得覆盖新实例。核对同 ID、旧子进程已回收、新状态可用，验证新进程启动失败、请求取消和关闭同时发生时的状态。 [上游重置实现](https://github.com/computer-agent-labs/terminal-use/blob/df3a3d4531dbb63ece50ce534a5044bcca017c68/src/mcp/tools/reset.ts)
3. 注册集合默认上限 `50`，包含仍保留最终状态的 Command Session。达到上限时按最后活动时间淘汰最久未用的会话，保留原因和重建配置。对淘汰或空闲回收的 Shell，原 ID 仍可按上游重建。已回收的 Command Session 返回可解释的错误。输出与工具操作均计入活动时间。空闲阈值 `6h`、扫描周期 `30min`、回收记录保留 `30d`，用可控制的时间和小上限覆盖阈值、淘汰顺序、重建、过期和关停。P2 再按原协议重跑 51 会话采集。 [上限样本](../../tests/testdata/upstream/v0.2.1/probe-caps.json)
4. 屏幕、历史、输入和输出缓存按既有上限及实际读取窗口控制内存，流式消费输出。根据实测记录额外限制的必要性和兼容影响。测试非法尺寸、超大分页参数和持续输出，检查错误返回后既有会话仍可读写。服务关闭停止回收计时，释放所有已登记会话并等待清理结果。

## 6. Windows 复验及 P2 交接

从仓库根目录运行以下命令。按阶段记录 Windows build、架构、Go 与依赖版本、测试命令和实际结果。普通构建使用 `CGO_ENABLED=0`，竞态检测使用支持 `-race` 的 Windows 工具链和单独的 PowerShell 会话。P0 探针有独立 Go 模块，涉及底层适配行为时，另在 `tests/p0probe/` 重跑受影响的用例。 [P0 复现命令](../building/p0-final-probe-fixes.md)

```powershell
go version
go list -m all
go mod verify
go vet ./...
$env:CGO_ENABLED = '0'
go test -count=1 ./...
go build ./...
```

```powershell
$env:CGO_ENABLED = '1'
go test -race -count=1 ./...
```

| 规划验收项 | P1 通过证据 |
| --- | --- |
| T02、T03、T05 | 产品根模块走通 PowerShell 和 CMD 的启动、输入、工作目录、环境、真实退出码和最终画面。覆盖两种重置与真实 Resize。 |
| T04、T06、T07 的核心路径 | 在 Windows 实机用代表性的 CLI 与全屏 TUI 验证键盘、进出备用屏幕及恢复主屏。经产品会话重跑 WSL 和授权 SSH 的单层交互，验证显式退出后原 Windows 会话继续可用。授权 SSH 可复用 P0 的本机 WSL 回环测试服务，T07 的两级嵌套按整体验收执行。 |
| T08–T11 | 记录 XTVERSION 正反例、中文和颜色单元格、历史页、光标与快照回放、完整 PNG 解码、键鼠模式及三类等待的结果。 |
| T13、T15 的核心路径 | 同会话有序、不同会话并行，等待或取消期间输出能推进。多轮核对退出、重置、销毁、关停后此次会话的进程、管道句柄和 goroutine。 |

每个可独立验证的实现步骤完成后提交 Git，正文写明摘要及 `workdocs/building/` 中的工作记录相对路径。验收在 `workdocs/audits/` 逐项记录 `PASS`、`FAIL` 或 `BLOCKED`、对应提交、复现方式和证据。缺少实机或授权环境时明确受阻项，继续可独立完成的检查。**产品终端核心的集成测试、Windows 代表性 CLI/TUI 实测和资源回收复验达到既有条件后，进入 P2。** [工作规范](../../RULE.md) · [P1 与 P2 验收范围](../../terminal-use-go-v1-plan.md)
