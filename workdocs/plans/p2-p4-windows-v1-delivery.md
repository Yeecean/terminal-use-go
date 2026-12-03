# Windows V1 成品开发计划（P2–P4）

本轮开发从 **P1 终端核心** 接到 **可在干净 Windows 上使用的 V1 发布包**。先让 `terminal-use.exe` 通过 stdio 驱动真实会话，补齐原版 13 个工具、本地 Attach 和 Skill，再把同一套工具接入认证后的远程 Streamable HTTP。最后用实际打包的二进制跑完用户使用路径，交付源码、Windows 压缩包、安装说明和测试记录。 [V1 工程规划书](../../terminal-use-go-v1-plan.md)

## 1. 实施基线与完成条件

- 最近一次提交 `6a62477` 记录了 P1 工作报告和 Windows 实测，报告所用代码基线为 `3fc1bf0`。按报告，已实现 ConPTY 生命周期、PowerShell/CMD 启动、VT 数据流、屏幕与 PNG、键鼠和等待、会话管理与回收。下一轮直接接入这些能力。 [P1 工作报告](../building/p1-windows-terminal-core-work-report.md)
- 上游兼容基准为 `computer-agent-labs/terminal-use v0.2.1`，提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68`。产品宿主为 Windows，首个可交付包面向已具备实机条件的 `windows/amd64`。WSL 和 SSH 从同一个 Windows ConPTY 会话进入。 [兼容样本](../../tests/testdata/upstream/README.md) · [Windows 范围](windows-only-scope.md)
- 成品须支持三条完整路径。**本地 Agent** 解压后即可通过 stdio 创建会话、操作、读取、截图和销毁。**本机用户** 可 Attach 到同一会话，看到已有画面并实时交互，退出 Attach 后仍可用 MCP 继续操作。**远程 Agent** 经受保护的 `/mcp` 操作服务端会话，连接断开后可在服务仍运行时重新接续。
- P1 报告记录了一次尚未归因的 SSH 提示符超时。下一轮在产品入口保留故障分类和安全诊断，把授权单层及两级 SSH 排入交付实测。第一阶段就落实 SSH 目标与第二台客户端的可用性，开发可独立推进的功能。 [P1 交接记录](../audits/p1-windows-terminal-core-verification.md) · [SSH 失败诊断](../building/p1-ssh-failure-diagnostics.md)

| 顺序 | 工作块 | 可运行结果 |
| --- | --- | --- |
| 1 | P2 · 可执行入口与 stdio | Agent 初始化成功，通过 MCP 在真实 PowerShell 中执行一轮会话操作。 |
| 2 | P2 · 全量工具与兼容场景 | 13 个工具可调用，覆盖退出后读取、复合输入、预览、Resize、淘汰和重建。 |
| 3 | P2 · Named Pipe Attach、CLI、Skill | 用户和 Agent 操作同一会话，能从 `skills-dir` 找到可用的操作指南。 |
| 4 | P3 · 认证后的 HTTP MCP | 远程客户端带凭据连接并使用同一组工具，取消、重连和关停都有明确结果。 |
| 5 | P4 · Windows 联调与发布包 | 在干净 Windows 上通过发布版 exe 完成 stdio、Attach、远程使用和会话回收。 |

每个工作块按功能实现、运行对应测试、记录、提交的顺序连续推进。选用 `cmd/terminal-use`、`internal/mcp`、`internal/attach` 和 `skills/` 作为新增功能入口。CLI 负责组装服务，两个 MCP 传输复用同一工具注册，Attach 经 `session` 取得会话。涉及终端内部的改动集中在实际接入需要的输出订阅、状态切换和资源收尾接口。 [项目工作规范](../../RULE.md)

## 2. P2 · 让本地 MCP 从真实 Windows 会话起跑

1. 在 `cmd/terminal-use/main.go` 提供 `terminal-use.exe` 入口。默认启动 stdio MCP，保留原版启动选项、`--help` 和 `--version`。按固定版本补齐 Shell、工作目录、尺寸、历史和 login 默认值的优先级。启动参数错误在 stderr 给出可读信息，stdio 模式下 stdout 留给 MCP 消息。 [CLI 基准](../building/p0-upstream-lock-and-baseline.md)
2. 在根模块锁定已验证过的官方 MCP Go SDK `v1.9.0`，直接使用其 stdio 传输和工具注册。`internal/mcp/server.go` 接收进程级 `Session Manager`。CLI 退出、stdio EOF 或服务退出信号触发一次关停，等待已创建终端和后续 Attach 资源收回。工具请求 Context 用于本次操作的等待与取消。
3. 首先交付 `terminal_create`、`terminal_list`、`terminal_type`、`terminal_read`、`terminal_destroy`。从实际启动的 exe 完成 `initialize → tools/list → 创建 → 输入 → 读屏 → 销毁`。测试命令通过求值生成唯一结果并按整行匹配，区分真正输出和命令回显。同一会话中先设置变量或切换目录，再发下一次请求验证状态保留。
4. 工具参数使用明确的 Schema、边界检查和业务默认值。区分省略字段和显式零值，例如 `timeoutMs: 0`、`quietMs: 0`、`idleMs: 0` 和 `preview: false`。调用结果分别处理 MCP 协议错误、工具 `isError`、普通文本和图像。退出状态、超时与回收通知按原版工具语义返回。 [工具 Schema 与注解](../../tests/testdata/upstream/v0.2.1/tools-list.json)
5. 在共享工具入口接好 `Manager.Prepare` 的返回语义。收到同 ID 重建通知时，在原版规定的场景返回重建原因、旧画面和重发提示。修改通过 `Session.Use`，普通读取和等待通过 `View`，同时处理读取过程中实例被重置或销毁的情况。输入和它的稳定等待处于同一个 `Use` 内。 [P1 会话接口约定](../building/p1-session-manager-core.md)

完成时用真实 MCP 客户端验证 PowerShell 和 CMD 启动、含空格工作目录、默认参数、未知会话、非法参数、取消请求后的继续读取及关闭服务后的资源回收。

## 3. P2 · 补齐 13 个工具及其组合行为

在 `internal/mcp/tools/` 为下列工具补齐注册、参数和结果映射。`tools/list` 逐项匹配固定基准中的工具名、参数、必填项、枚举、边界和 `annotations`。Schema 中的描述性默认值也应落实到行为测试。 [基础调用样本](../../tests/testdata/upstream/v0.2.1/probe-windows.json) · [交互调用样本](../../tests/testdata/upstream/v0.2.1/probe-interactive.json)

| 工具 | 要做的功能及通过条件 |
| --- | --- |
| `terminal_create` | 支持原版的 `label`、`shell`、`cwd`、`env`、`command`、`login`、尺寸、历史和主题。区分持久 Shell 与一次性命令，按原版就绪规则返回。接入 Attach 后给出可运行的本机命令。 |
| `terminal_list` | 显示活跃会话、已退出 Command Session、标签、主题、最后活动和回收记录。验证上限达到后列表和重建通知。 |
| `terminal_destroy` | 释放实际 PTY、进程及对应管道，删除登记或清除回收记录。再次访问已明确销毁的 ID 返回未知会话。 |
| `terminal_type` | 普通文本、换行、bracketed paste 及普通粘贴降级，返回稳定等待结果和当前画面。 |
| `terminal_press` | 转发键名、组合键和重复次数，覆盖 Enter、Ctrl+C、方向键和备用屏幕输入。 |
| `terminal_wait` | 保留 `command`、`pattern`、`quiet`、超时和退出信息，请求携带进度令牌时按原版发送进度。Windows Shell 显示静默推测提示，Command Session 使用真实退出码和最终画面。 |
| `terminal_read` | 当前页、历史页、越界页、软换行、高亮和光标标记。已退出命令可读最后画面。 |
| `terminal_screenshot` | PNG `ImageContent`、指定 `filePath`、超过原版 2 MiB 阈值时写临时文件。完整解码 PNG，验证历史页和当前页对应不同内容。 |
| `terminal_click` | 默认预览并返回带标记 PNG，预览时 PTY 写入为零。`preview: false` 才按当前鼠标模式发送事件。 |
| `terminal_scroll` | 支持启用鼠标模式的滚轮、备用屏幕的方向键回退、普通提示符的工具错误。 |
| `terminal_batch` | 支持 `type`、`paste`、`press`、`click`、`scroll`、`wait` 六类动作，全部校验成功后才发第一个动作。按原版逐步稳定，首个执行失败即停止，返回完成进度和画面。 |
| `terminal_resize` | 支持只给一维，从子进程、VT 和重建后的配置三处确认尺寸。 |
| `terminal_reset` | 软重置擦除屏幕与历史并保留进程。硬重置按原版覆盖配置和沿用 ID，显式重跑 Command Session。 |

### 批处理与状态变化

- 批处理每次 `1–50` 个动作，解析时校验每类动作所需字段、正则和数值；失败时检查第一个动作也未生效。执行时复用底层输入、鼠标和等待方法，用一个 `Session.Use` 保证整批操作有序，等待期间 PTY 持续解析输出。默认逐步静默 `100ms`，单步上限 `2000ms`，末尾默认 `200ms` 静默和 `5000ms` 最大等待。固定等待与 pattern 等待照原版分别处理。 [批处理基准](../../tests/testdata/upstream/v0.2.1/tools-list.json)
- 测试全部成功、后续动作校验失败、执行到中途遇到无鼠标模式、pattern 超时、进程退出和请求取消。中途停止时验证之前动作的实际结果，后续动作保持零输入。
- Command Session 用确定会以 `3` 退出且立即打印末行的程序验证。等待取到真实退出码，读屏和截图保留最后内容，普通输入返回已退出，显式硬重置再运行一次。交互 Shell 意外退出时测试同 ID 重建所给提示及后续重发。
- 重跑产品协议层的 51 会话用例。前 51 次创建按计划完成，注册集合为 50、出现 1 条回收记录，访问最久未用的 Shell 后按原 ID 重建且仍遵守限额。补充已退出命令、已回收命令和空闲回收用例，使用可控时钟完成长周期场景。 [51 会话基准](../../tests/testdata/upstream/v0.2.1/probe-caps.json)
- 将 P1 已有的正则匹配超时、截图和快照单元格上限、慢操作取消等用准确的工具结果向调用方呈现。截图写到文件时明确返回 Windows 服务端路径。远程客户端获取小图通过内联 PNG，大图依照原版文件行为。 [P1 已知限制](../audits/p1-windows-terminal-core-verification.md)

### 协议跑通条件

对实际 exe 跑 `tools/list` 和 15 步基础、28 步交互、容量序列。归一化 PID、时间、会话 ID 和绝对路径等动态字段，保留成功或失败、输出、可见状态和实际退出码。PNG 断言 MIME、完整解码和画面语义。覆盖工具错误、协议错误和成功结果三种收尾，并在文档写明可观察的行为差异。 [样本运行与归一化规则](../../tests/testdata/upstream/README.md)

## 4. P2 · 完成本地 Attach 和可安装 Skill

### Named Pipe 服务

1. 在 `internal/attach/` 用 `Microsoft/go-winio` 建立 `\\.\pipe\terminal-use-<pid>-<sessionId>`。管道只接收本机连接，ACL 授予当前运行账户所需访问权。MCP 创建成功后提供带准确 pipe 地址的 `attach` 命令。管道跟随会话 ID，按原版处理 Shell 退出、同 ID 重建、淘汰后的暂存、显式销毁和记录过期。
2. 复用 `1` 字节类型、`4` 字节大端长度和载荷的帧格式。`DATA=0x01` 双向传输原始字节，`RESIZE=0x02` 载荷为 `cols,rows`，`DETACH=0xFF` 结束该连接。读取固定头后先检查长度与类型，再读载荷。Resize 走与 MCP 一致的尺寸校验和串行边界。 [Attach 帧基准](../building/p0-upstream-lock-and-baseline.md) · [实际管道采集](../../tests/testdata/upstream/v0.2.1/probe-attach.json)
3. 在 PTY 输出更新 VT 的同一同步边界内捕获快照及输出订阅起点。新连接先回放屏幕、模式和最多 `1000` 行历史，再顺序交付采集点之后的输出。快照编码和 pipe 写入在同步边界外。替换实例时以实例身份阻挡旧输出，按原版规则让现有连接接续同 ID 的新实例。
4. 为每个连接设置按字节计量的有界发送队列和关闭路径。慢客户端超过队列或写期限后关闭该连接，PTY 和其他客户端继续消费。两个 Attach 客户端与 MCP 共用会话输入顺序。服务退出时关闭 listener、取消客户连接并等待读写 goroutine 收尾。

### Attach CLI 与 Skill

1. 按上游实现 `attach <id>`，保留显式 `--socket` 和 `--resize`，默认沿用会话尺寸。通过 `x/term` 和 Windows 控制台接口进入所需 Raw Mode，处理 UTF-8/ANSI、控制键和尺寸变化。`Ctrl+]`（`0x1D`）结束附着，Detach、断连、参数错误及进程退出均恢复本机控制台状态。
2. 让 `skills-dir` 返回随包分发且存在的目录，处理 exe 从含空格目录启动以及当前目录与安装目录不同。按上游来源制作 `skills/` 内容，保留版权许可。可直接复制的示例覆盖创建 Shell、输入、`pattern` 等待、检查画面、截图、批处理，最后将 Attach 命令交给 Windows 本机用户。
3. 用实机 console 上的产品 CLI 测试默认尺寸、`--resize`、双向输入、特殊键、`Ctrl+]`、断开后可重连，以及 Raw Mode 的恢复。再用两客户端夹具覆盖回放期间持续输出、慢客户端饱和、读取部分帧后断开、超长帧、跨账号 ACL 拒绝和 Shell 重建后接续。输出使用有序编号，逐项验证首屏、回放交界、实时阶段，要求每个有效标记恰好出现一次。

P2 的完整用户场景为 Agent 创建 Shell，用户 Attach 看见已有画面并输入，Agent 读到同一状态并 Resize，用户 Detach，Agent 继续操作和销毁会话。`skills-dir` 返回的安装材料应足以独立走完这一场景。 [原版交互与 Attach 记录](../building/p0.2-interactive-and-attach.md)

## 5. P3 · 交付认证后的远程 Streamable HTTP

### 服务与配置

1. 在 `internal/mcp/transport.go` 用官方 SDK 的 Streamable HTTP handler 提供 `/mcp`。启动入口为 `terminal-use.exe --transport http --listen 127.0.0.1:8765`，HTTP 默认监听回环。复用 stdio 的工具定义和处理逻辑。HTTP 进程级 Manager 持有终端，SDK 负责 MCP 握手、协议会话、通知和请求流。新的已认证 MCP 连接可继续使用在该进程存活的终端 ID。 [V1 HTTP 合同](../../terminal-use-go-v1-plan.md#8-启动与远程接入)
2. 计划以单信任域 Bearer 令牌作为首版配置，启动时从 `TERMINAL_USE_HTTP_TOKEN` 取得。缺失或空白令牌使 HTTP 模式启动失败。用 SDK 支持的认证入口保护整个 handler，使 POST、流式 GET 和 DELETE 均先通过认证。令牌由服务认证组件持有，从新建子进程的继承环境中按 Windows 大小写规则移除认证变量。无效凭据在工具调用之前被拒绝。
3. 对有效监听 Host 或部署中明确配置的可信 Host 做匹配。CLI 客户端可省略 Origin，出现 Origin 时按精确允许项处理。首版远程说明采用 HTTPS 反向代理到回环后端的部署方式。代理校验外部 Host，向后端发送约定的 Host，保留认证头和流式传输，后端仅从本机访问。受控加密网络中的使用条件按工程规划书说明。 [远程访问边界](../../terminal-use-go-v1-plan.md#81-最小安全边界远程上线必需不属于额外产品功能)
4. 设置有限的请求头、请求体和并发资源预算。请求体超限在调用工具前返回。传输超时覆盖慢请求，并允许合法的最长 `terminal_wait` 与流式响应。把配置、拒绝原因和必要的工具元数据写入日志，包括工具名、会话 ID、耗时和结果。过滤 Authorization、环境变量和终端正文。
5. 客户端取消、HTTP 断开与 MCP 协议会话过期结束对应请求或流。明确销毁、会话回收或服务停止负责关闭 Windows 终端。服务停止先结束接入并取消在途请求和流，再等待终端与连接收尾。测试连接仍在打开的情况下停止服务。远程工具返回的本地 Attach 命令由运行服务的 Windows 主机用户使用。

### 远程用户路径

- 验证无令牌配置启动失败，以及缺失或错误凭据、无效 Host/Origin、超限请求分别被拒绝。有权客户端通过实际 HTTP MCP 初始化后，工具列表和代表性文本、图像、错误结果与 stdio 一致。
- 从第二台授权设备通过发布说明中的 HTTPS 接入。创建 Shell 并保存 ID，设置会话内变量，主动取消一次等待，再断开并重新初始化 MCP 连接。用原 ID 读取画面并执行命令确认变量保留。窗口中同时跑一个互不影响的会话。
- 通过 HTTP 创建 Command Session，校验退出码、末行和 PNG。再从 Windows 本机 Attach 到 HTTP 创建的活跃 Shell。对显式销毁与 HTTP 服务停止分别确认进程、Named Pipe、连接及 goroutine 收尾。
- 随 README 提供一个已经实测的 MCP 客户端配置、连接命令和拒绝诊断说明。配置示例使用凭据占位符，成品说明明确远程权限属于该 Windows 运行账户的单一信任域。 [P3 开发要求](v1-development-instructions.md#p3-认证后的远程-streamable-http)

## 6. P4 · 把所有能力串成 Windows 发布版

用同一份发布候选二进制运行以下用户场景。开发中的功能测试可与上一阶段复用，交付记录注明实际 Windows 版本、架构、Go 版本、产品提交、测试命令和结果。 [T01–T17 定义](../../terminal-use-go-v1-plan.md#10-测试与验收矩阵)

| 验收项 | 发布候选的实际通过条件 |
| --- | --- |
| T01 · MCP | stdio 和 HTTP 完成初始化和 13 个工具对照；接口成功、工具错误、协议错误及图像结果可区分。 |
| T02、T03、T05 · Win32 会话 | PowerShell/CMD 的路径与进程状态、交互及真实 Resize，命令退出码与最终画面，重置、销毁及退出清理均在 exe 上通过。 |
| T04、T06 · WSL、TUI、REPL | 从 Windows 进入 WSL，实机操作 Vim 等全屏程序及一个 REPL，验证备用屏幕、返回主屏、输出和退出。若测试环境提供 Top/htop，覆盖其退出和屏幕恢复。 |
| T07 · SSH | 从 Windows `ssh.exe` 登录授权测试主机；在第一层内进入第二层授权主机，保持同一 Windows Session ID。执行区分两层的输出，Resize 后核对新尺寸，逐层退出并核对回到 Windows。保持主机密钥校验和已有的脱敏诊断。 |
| T08–T11 · 终端操作 | XTVERSION 写回、中文/宽字符、颜色、软换行、不同历史页、键鼠、批处理、等待三种模式、光标及 PNG 解码均可从产品路径观察。 |
| T12、T13 · Attach 与并发 | 初始回放和实时输出有序且各一次，双向输入和多客户端共用会话，慢客户端超限后，同会话其他客户端及 PTY 继续读写，Detach 恢复控制台模式。覆盖读取、输入、等待、Resize 和重建并行的场景。 |
| T14 · 远程 | 通过第二台授权设备跑完 HTTPS 认证、拒绝未授权访问、取消、断线重连、同一会话继续操作及停机清理。 |
| T15 · 回收 | 多轮自然退出、Destroy、硬重置和关停。按会话核对进程和管道端点，记录 goroutine 返回基线。覆盖 51 会话、快照发送拥塞、HTTP 取消和服务停止。 |
| T16、T17 · 构建与分发 | 构建无 CGO 的 Windows exe，在无 Go 和 Node.js 的 Windows 普通用户环境解压启动，按 README 接入 stdio、远程 HTTP 和 Attach，`skills-dir` 能打开随包指南。 |

本轮实施使用已有的正例与失败对照方法。对 Attach 至少检查漏掉一个回放交界标记时的失败结果。对认证使用真实无效令牌请求。针对回收保留已有的额外句柄负例，截图使用截断 PNG 校验完整解码断言。将失败原因对应到实际功能层，避免仅用成功退出码推断整条链路正常。缺授权设备、测试主机或 Windows 条件时记录具体 `BLOCKED` 和已覆盖范围，继续打包及可运行的测试。完整 V1 交付要求本表必需路径有实测结果。 [P1 回收验证方法](../building/p1-session-resource-cleanup.md) · [P0 正反例记录](../building/p0-final-probe-fixes.md)

在 Windows 根模块运行，常规构建和竞态检测使用独立 PowerShell 会话。竞态检测使用项目已验证的 Windows 工具链。

```powershell
go version
go env GOOS GOARCH
go mod verify
go mod tidy -diff
go list -m all
$env:CGO_ENABLED = '0'
go vet ./...
go test -count=1 ./...
$terminalUseReleaseDir = Join-Path ([System.IO.Path]::GetTempPath()) ('terminal-use-v1-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $terminalUseReleaseDir | Out-Null
go build -trimpath -o (Join-Path $terminalUseReleaseDir 'terminal-use.exe') ./cmd/terminal-use
go version -m (Join-Path $terminalUseReleaseDir 'terminal-use.exe')
```

```powershell
$env:CGO_ENABLED = '1'
go test -race -count=1 ./...
```

## 7. 打包、文档和交付顺序

1. 发布目录内含 `terminal-use.exe`、`README.md`、`skills/`、`LICENSE` 和所需第三方声明。源码交付含 `go.mod`、`go.sum`、测试与当前 `third_party/tuios-vt` 替换目录。按实际构建产物列出直接及传递依赖、适用许可证、本地 VT 的 `LICENSE`/`NOTICE`、上游版权和随产物分发的字体声明。 [许可记录起点](../building/p0-review-licenses.md) · [P1 VT 补丁记录](../building/p1-vt-hard-linefeed-wrap.md)
2. README 给出解压后直接运行的路径，含带空格路径引用、stdio 客户端配置、`skills-dir`、Attach 命令、远程令牌配置和 HTTPS 接入。写明 Windows 主机路径、截图文件位置、两类会话退出行为、Windows `command` 静默降级、常见错误和实测支持的版本与架构。将 Node.js 和 Go 放在开发/采样说明中，发布版使用者只需 exe 和随包材料。
3. 生成 `terminal-use-<版本>-windows-amd64.zip` 和 SHA-256 校验文件。记录版本号、源码提交、构建命令和校验值，以压缩包解出的 exe 完成最终联调。包内 `--version`、README 和压缩包命名用同一个产品版本。测试设备上的样本仅使用合成数据和临时凭据。
4. 各工作块写入 `workdocs/building/`，按项目规则提交，提交正文包含本块功能摘要和工作文档的仓库相对路径。最终工作报告链接二进制、压缩包校验值、源码提交和 Windows 实测记录，列出实测范围及真实的失败或受阻项。 [Git 与工作文档规范](../../RULE.md)

首个提交从 `cmd/terminal-use`、`internal/mcp/server.go` 和 stdio 基础工具开始。第一个运行目标是一条以真实 PowerShell 输出证明成功的 MCP 调用链。沿同一入口依次接入全部工具、Attach 和认证 HTTP，最后发布这一套可执行文件。
