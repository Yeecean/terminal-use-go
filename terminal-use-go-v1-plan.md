# terminal-use-go V1 工程规划书

> 版本：1.1 · 日期：2026-12-02  
> 状态：Windows 终端核心及会话管理已实现。下一轮从 P2 开始交付 V1 成品。
>
> 上游参考：[computer-agent-labs/terminal-use](https://github.com/computer-agent-labs/terminal-use)（已锁定 v0.2.1，提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68`）。

## 1. 项目定位

使用 Go 重构 terminal-use，使本地或远端 AI Agent 可以通过 MCP 控制 Windows 本机独立的真实交互式终端，运行本机命令行工具、PowerShell、CMD，以及从 Windows 会话启动的 WSL、SSH 及嵌套 SSH，完成系统维护及其他通用终端任务。

V1 采用行为兼容移植，不逐行翻译 TypeScript，不重新设计通用运维平台。原版已经提供 stdio MCP 控制，因此唯一新增的产品功能为 **经过认证的远程 Streamable HTTP MCP 接入**。

### 1.1 强制工程原则

- 使用 Go 实现，不依赖 Node.js、浏览器或 GUI 运行时；优先支持无 CGO 构建，尽可能交付单个可执行文件。
- 功能、工具名称、参数、默认值、返回结果和交互语义以锁定的上游版本为准。
- 优先使用成熟的开源库。已有库能够完成的 PTY、VT 解析、截图、输入编码、状态回放和 MCP 协议，不得重新实现。
- 仅在第三方库不能满足已确认的兼容需求时编写必要的薄适配代码；替换或补充依赖应有测试证据和决策记录。
- 当前版本仅适配 Windows，必须验证 ConPTY、PowerShell、CMD、WSL 和 Windows 本地 Named Pipe Attach。原生 Linux、macOS、Unix PTY 与 Unix Domain Socket 不属于当前开发或验收范围；WSL/SSH 仅指从 Windows 会话启动的终端程序。
- SSH 和 WSL 均作为 Windows 会话中的普通终端程序运行，不开发专用 SSH 客户端、WSL 引擎或远程机器管理模块。

## 2. V1 功能范围

### 2.1 必须实现

| 能力 | 要求 |
|---|---|
| 终端会话 | 多个独立的真实 ConPTY 会话，持续保留 Shell 状态 |
| Shell Session | 持续运行交互式 Shell，支持原版环境及启动配置 |
| Command Session | 运行指定程序，退出后保留最终画面和退出状态 |
| 文本与截图 | 基于同一 VT 状态读取屏幕、滚动历史、生成 PNG |
| 键鼠交互 | 输入、粘贴、组合键、鼠标点击及滚动、Resize |
| 等待与批处理 | 保留原版 command、pattern、quiet 等待以及批量交互 |
| 本地 Attach | 用户可附着到 Agent 正在操作的终端，支持回放和实时交互 |
| 本地 MCP | stdio，工具行为兼容原版 |
| 远程 MCP | Streamable HTTP，认证、网络访问限制、请求取消与会话解耦 |
| Agent Skill | 复用原版使用指南，并适配 Go 版安装与命令示例 |

### 2.2 明确排除

独立 Core Runtime、专用 SSH/WSL 模块、运维专用 Tools、多机器控制面板、数据库、持久化任务队列、复杂 RBAC、多租户、独立 REST API、GUI、后台服务重启后的会话恢复、自研 Shell Integration、插件系统均不属于 V1。

不开发 PTY/ConPTY 驱动、ANSI/VT 解析器、字体渲染器、PNG 编码器、SSH 协议、MCP 协议、身份认证协议。正式后台服务安装器、自动升级和公网隧道集成不纳入首版，允许用户使用操作系统或外部设施部署。

当前版本不适配原生 Linux/macOS，不交付 Unix PTY、Unix Domain Socket 或跨平台构建承诺。WSL 和 SSH 测试不构成对对应宿主系统的原生支持。

## 3. 架构

```mermaid
flowchart TD
    A[本地 Agent] --> B[stdio]
    C[远端 Agent] --> D[HTTPS / Streamable HTTP]
    D --> E[认证及访问限制]
    B --> F[官方 MCP Go SDK]
    E --> F
    F --> G[13 个 MCP Tools]
    G --> H[Session Manager]
    H --> I[Terminal Session]
    I <--> J[xpty: ConPTY]
    I <--> K[tuios.dev/vt]
    K --> L[tuios.dev/shot]
    K --> M[vt/snapshot]
    M --> N[本地 Attach]
    J <--> O[PowerShell / CMD / CLI / SSH / WSL]
    N <--> I
```

MCP 传输层仅处理协议与请求，不直接拥有 PTY。Session Manager 在进程内管理终端；每个 Session 持有 PTY、VT 模拟器及自己的生命周期。文本、截图、Attach 回放均以 VT 状态为准。

stdio 和 HTTP 是同一程序的两种启动模式，复用相同工具实现；V1 不要求不同进程之间共享会话，也不要求同时开启两种 MCP 传输。

## 4. 确定的精简工程结构

以下为当前正式结构。不得为了抽象或预留未来功能擅自增加大型子系统。

```text
terminal-use-go/
├── cmd/
│   └── terminal-use/
│       └── main.go
├── internal/
│   ├── terminal/
│   │   ├── terminal.go
│   │   ├── spawn.go
│   │   ├── input.go
│   │   ├── screen.go
│   │   ├── screenshot.go
│   │   └── wait.go
│   ├── session/
│   │   ├── session.go
│   │   └── manager.go
│   ├── attach/
│   │   ├── server.go
│   │   ├── client.go
│   │   ├── framing.go
│   │   └── socket_windows.go
│   └── mcp/
│       ├── server.go
│       ├── transport.go
│       └── tools/
├── skills/
├── tests/
├── go.mod
├── go.sum
├── LICENSE
└── README.md
```

允许按 Go 编译约束增加 `_windows.go` 及必要的测试文件；Attach 使用 `socket_windows.go`。业务功能不因此新增顶层目录。测试可按单元、集成、兼容性及 Windows 使用场景进行组织。

| 文件/模块 | 职责 |
|---|---|
| `cmd/terminal-use/main.go` | 解析参数、选择启动模式或 Attach 子命令、信号处理 |
| `terminal/terminal.go` | 组合 PTY 与 VT，管理双向数据流、状态快照与关闭 |
| `terminal/spawn.go` | Shell/Command Session 启动参数、cwd/env/login、平台适配 |
| `terminal/input.go` | 文本、粘贴、按键、鼠标及模式适配 |
| `terminal/screen.go` | 屏幕/历史分页、软换行、高亮区域提取 |
| `terminal/screenshot.go` | 将 VT 状态交给 shot，适配主题、光标、点击预览 |
| `terminal/wait.go` | 输出活动跟踪、静默等待、正则匹配、Windows 命令等待降级 |
| `session/session.go` | 单会话元数据、操作串行化、退出/重置、终端状态 |
| `session/manager.go` | 会话 ID 分配、注册、查找、销毁、资源回收 |
| `attach/` | 本地 IPC、回放、实时输入输出、Raw Mode、客户端恢复 |
| `mcp/server.go` | 注册工具、服务初始化、原版说明及 Skill 接入 |
| `mcp/transport.go` | stdio / HTTP、认证边界、请求生命周期 |
| `mcp/tools/` | 13 个工具的 Schema、参数验证、结果映射；不直接操作平台 API |

依赖方向：`cmd → mcp / attach → session → terminal → 第三方终端库`。Attach 所需会话接口通过 session 提供，避免与 MCP Tools 形成循环依赖。

## 5. 依赖复用清单

Windows P0 探针已完成依赖组合验证，结果见最终验收记录。产品实现按各阶段引入依赖，将已验证的版本写入根模块 `go.mod`、`go.sum`，并在产品代码中复跑相关用例。 [P0 最终验收](workdocs/audits/p0-windows-exit-verification.md)

| 功能 | 首选依赖 | 候选版本/方式 |
|---|---|---|
| Windows ConPTY | [charmbracelet/x/xpty](https://pkg.go.dev/github.com/charmbracelet/x/xpty@v0.1.4) | v0.1.4 |
| VT 模拟与终端状态 | [tuios.dev/vt](https://pkg.go.dev/tuios.dev/vt@v0.3.3) | v0.3.3 |
| 状态序列化和回放 | [tuios.dev/vt/snapshot](https://pkg.go.dev/tuios.dev/vt@v0.3.3/snapshot) | 随 vt 锁定 |
| PNG 截图 | [tuios.dev/shot](https://pkg.go.dev/tuios.dev/shot@v0.2.1) | v0.2.1 |
| ANSI / 键鼠编码 | [charmbracelet/x/ansi](https://pkg.go.dev/github.com/charmbracelet/x/ansi) 与 VT 库 | 统一依赖版本 |
| MCP | [官方 Go SDK](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk@v1.9.0/mcp) | v1.9.0 |
| Raw Mode | [golang.org/x/term](https://pkg.go.dev/golang.org/x/term) | 验证后锁定 |
| Windows Named Pipe | [Microsoft/go-winio](https://github.com/microsoft/go-winio) | 验证后锁定 |
| 正则匹配 | Go `regexp`；必要时 [regexp2](https://github.com/dlclark/regexp2) | 根据上游兼容测试决定 |
| 其他 | `net`、`net/http`、`os/exec`、`io`、`sync`、`context`、`time`、`encoding/binary`、`log/slog` | Go 标准库 |

技术验证必须检查 vt、shot、ansi 及其 Ultraviolet 等传递依赖的版本兼容性；不得直接无约束升级全部依赖。确有问题时，优先更换兼容版本或复用同类库，而不是编写新终端引擎。Windows PTY 候选替代项为 `charmbracelet/x/conpty`，VT 候选替代项为 `charmbracelet/x/vt`。替换后仍须通过对应能力测试。

## 6. 核心模块实现规范

### 6.1 PTY 与进程启动

使用 xpty 创建并启动真实 ConPTY；启动参数通过 `os/exec` 等标准接口组织，按照上游处理默认 Shell、login、cwd、env 和 command 模式。PowerShell/CMD 的命令参数及引号行为以原版为准。Command Session 需要通过对应 Shell 的命令模式执行，而不是简单地按空格拆分命令。

xpty 的创建、启动、Read/Write、Resize、WaitProcess 和 Close 是主要复用入口，准确签名以锁定版本为准。必须验证 Windows 的进程退出等待和句柄回收。Shell 进程的生命周期不得依赖单次 MCP 请求的 Context。

### 6.2 VT 数据流

```text
Agent / Attach 输入 ──→ 输入编码与串行写入 ──→ PTY ──→ Shell
PTY 输出 ──→ VT Emulator ──→ 文本 / 截图 / Snapshot
                         └──→ 终端协议应答 ──→ PTY
PTY 输出 ──→ 本地 Attach 实时广播
```

必须处理程序发出的终端查询及模拟器生成的应答，不得只实现单向输出解析。以 VT 库提供的屏幕单元格、光标、滚动历史、软换行、Alternate Screen、终端模式为主要状态接口。

优先复用 `NewWithScrollback`、`Write`、`CellAt`、`ScrollbackRows`、`RowSoftWrapped`、`GetModes`、`Resize` 等 API。名称为候选 API，开发时核对精确签名。若库的回放或读取不完整，先建立最小复现和兼容性测试，再选择现有能力补足。

### 6.3 输入、读取与截图

输入遵循原版 `terminal_type` 的换行/粘贴语义和 `terminal_press` 的键名格式。Bracketed Paste、Application Cursor、鼠标协议等由当前 VT 模式决定。优先调用 VT/ANSI 的既有编码函数，仅编写字符串键名、坐标和修饰键适配。扩展键盘编码器不应被误当作全部传统按键的替代。

屏幕读取实现原版分页、软换行合并及高亮区域描述。`page: 0` 为当前画面，后续页从 scrollback 获取。文本和截图必须来自同一渲染状态，不直接将 ANSI 原始输出返回为屏幕文本。

截图优先复用 `shot.FromScreen`、`shot.RenderPNG` 等现有接口，仅适配主题、光标、点击预览与 MCP ImageContent。不得自研字体或图像渲染引擎。截图要求语义一致，不要求与 xterm 原版逐像素一致。

### 6.4 会话与并发

- Session Manager 负责所有会话的注册、查找和删除；一个 Session 独占一个 PTY 和 VT 实例。
- 同一会话的 MCP 交互按原版语义串行执行；不同会话可并行。长时间等待不得持有阻塞 PTY 输出解析的锁。
- PTY 输入、VT 状态更新、Resize 与快照必须有明确同步规则；禁止并发修改未声明线程安全的第三方对象。
- 进程退出后保留最终画面和退出状态。Command Session 不自动重复执行；硬重置可按上游语义重新运行。Shell 意外退出和回收后的行为以源码及兼容测试为准。
- MCP 请求超时、取消或 HTTP 断线只结束对应请求，不自动终止后台终端；进程级服务关闭、明确销毁或回收策略可终止会话。
- 限制会话数、屏幕尺寸、历史长度、Attach 队列、HTTP 请求体和输出大小。资源限制应明确返回错误，不允许无界增长。

默认列数 120、行数 30、scrollback 5000、login 关闭。P1 已按固定上游实现注册上限 50、空闲回收 6 小时、扫描周期 30 分钟和回收记录保留 30 天。 [上游默认值](workdocs/building/p0-upstream-lock-and-baseline.md) · [P1 会话管理](workdocs/building/p1-session-manager-core.md)

### 6.5 Wait

| 模式 | 实现策略 |
|---|---|
| command（交互 Shell） | 按上游 Windows 行为退化为 2 秒静默推测；不伪造退出状态，不引入 Unix 前台进程组判断 |
| command（Command Session） | 等待进程退出并返回真实退出状态 |
| pattern | 匹配当前屏幕，保留原版多行及标志位语义 |
| quiet | 根据最后输出时间和连续静默时长进行等待 |

按照上游 README，输入类工具默认 idle 200ms，等待上限 10s；`terminal_wait` 默认超时 30s、最大 10min，quiet 默认 1s；Windows Shell 的默认 command 等待降级为 2s 静默推测。最终以固定源码版本验证各字段、边界和响应。

静默不等于命令完成。Windows、SSH、WSL、嵌套 Shell 或 REPL 内部命令无法通过外层 Shell 的前台进程组可靠判断完成，使用 pattern/quiet 并保留原版限制及提示。不要编造退出码，不新增 Shell Integration。

### 6.6 本地 Attach

复用 `snapshot.Capture`、`snapshot.Replay` 等 API 恢复屏幕、历史及终端模式。通过 Windows Named Pipe 进行本地双向传输；`x/term` 处理 Raw Mode 和恢复。

帧类型、长度、字节序、Attach 命令参数、默认 Resize 行为、Detach 键（上游 README 为 Ctrl+]）以锁定版本源码为准。不得擅自修改上游帧协议。支持初始快照与实时输出的有序切换，避免遗漏输出或重复回放；慢速 Attach 客户端不得阻塞 PTY。多客户端附着时，输入与 Resize 必须按照确定的顺序处理。

Windows Named Pipe 使用限制到当前授权用户的 ACL。禁止将 Attach IPC 暴露到公网。

## 7. MCP 接口规范

完整复用上游 13 个工具的功能边界，不新增 `execute`、`ssh_connect` 或系统运维专用工具。

| 工具 | 实现职责 |
|---|---|
| `terminal_create` | 创建 Shell/Command Session；处理原版 label、cols、rows、shell、cwd、env、login、scrollback、theme 等参数 |
| `terminal_list` | 列出会话及其状态 |
| `terminal_destroy` | 销毁指定会话并回收资源 |
| `terminal_type` | 输入文本、换行及 paste |
| `terminal_press` | 发送键名、组合键和控制键 |
| `terminal_wait` | command/pattern/quiet 等待 |
| `terminal_read` | 返回屏幕或历史分页文本及相关状态 |
| `terminal_screenshot` | 返回 PNG ImageContent |
| `terminal_click` | 单元格点击及点击预览 |
| `terminal_scroll` | 鼠标滚动 |
| `terminal_batch` | 按原版规定顺序执行一组交互并返回结果 |
| `terminal_resize` | 同步 PTY 与 VT 尺寸 |
| `terminal_reset` | 软重置屏幕/历史或按 `hardReset` 重启进程 |

除 create/list 外使用原版 `sessionId`。表中不是完整 Schema；必须以原版 `tools/list` 结果和工具源码生成兼容性基准，包含 required、默认值、枚举、约束、响应 content/structuredContent、错误和边界行为。不得根据本规划表自行发明字段。

批处理复用同一内部工具能力，不重复实现输入协议；需要避免批处理持锁后嵌套调用导致死锁。远程 MCP 仍使用原版工具名称、参数与返回格式。

## 8. 启动与远程接入

以下为建议 CLI 合同，保留原版已有选项；新增 HTTP 参数的具体拼写由本规划确定为实现目标。

```bash
# 默认：stdio MCP
terminal-use

# 原版常用终端选项
terminal-use --cols 100 --rows 40 --scrollback 5000

# 新增：远程 HTTP MCP（默认仅回环监听）
terminal-use --transport http --listen 127.0.0.1:8765

# 本地 Attach；允许按原版指定 IPC 地址和 --resize
terminal-use attach 1

# 原版 Skill 目录
terminal-use skills-dir
```

HTTP endpoint 建议 `/mcp`，使用官方 Go SDK `NewStreamableHTTPHandler` 及其受支持的传输选项。不手写 JSON-RPC、MCP 握手、SSE 或 Streamable HTTP。Session Manager 与 HTTP 连接/MCP 协议会话解耦，断线重连后的授权客户端可以继续访问仍存活的终端。

### 8.1 最小安全边界（远程上线必需，不属于额外产品功能）

- V1 仅支持单用户、单信任域。获得终端访问权限等价于拥有运行账户的命令执行权限；不可将其描述为细粒度受限运维接口。
- 默认普通用户运行，不自动提权；本地 Agent 专用账户及 SSH 凭据由部署者管理。不自动转发 SSH Agent 或绕过 SSH 主机密钥验证。
- HTTP 默认绑定回环地址。必须为所有 MCP 请求及相关流建立认证边界；无认证配置时拒绝启动 HTTP 模式或拒绝所有请求。认证优先复用 SDK 支持的中间件或成熟外部认证代理。代理必须防止后端被绕过。
- 远程访问必须经 HTTPS 或受控加密网络，并验证 Host/Origin 等传输安全要求。不得将裸 HTTP 或无认证 MCP 直接暴露到公网。认证方式须与目标 MCP 客户端兼容；特定托管客户端的 OAuth 兼容不作未经测试的承诺。
- 记录连接、身份、工具名、会话 ID、时间、结果状态等必要元数据。默认不记录完整终端文本、环境变量或认证秘密。终端输出仍可能包含敏感信息，访问者必须属于同一信任域。
- 请求超时、取消、无效参数、超限和进程退出必须有明确结果；不能因客户端异常造成无限资源消耗。

不引入数据库、多租户或独立安全平台。HTTPS、OAuth 等优先由现有设施提供。

## 9. 开发规程与阶段门禁

### P0 — 锁定参考版本及验证依赖

1. 获取上游 0.2.1 对应的源码提交，确认 `package.json`、LICENSE 和工具注册表，记录 commit SHA；如版本无法映射，先报告差异，不默默改用 main。
2. 使用参考实现导出 `tools/list` JSON，梳理全部 13 个工具、CLI、Attach 协议、Skill、会话回收逻辑及现有测试。保存为兼容性基准。
3. 建立最小验证程序，测试 xpty + vt + snapshot + shot 的组合，核对 Go toolchain 和传递依赖版本。
4. 在 Windows 实机验证 ConPTY、退出、Resize、交互式程序、Unicode、协议应答、截图和 Attach 回放；验证从 Windows 会话进入 WSL 及受控测试 SSH 环境。
5. 检查许可证、字体资产再分发要求，锁定通过验证的版本。若无法使用 CGO=0，提交具体原因及可行替代方案。

**门禁：** 未证明核心依赖可工作前，不进入完整功能移植。缺失测试环境必须标记 BLOCKED，而非 PASS。

### P1 — 终端核心与会话

在精简目录内实现启动、数据流、输入、屏幕、截图、等待、Session Manager；覆盖 Shell 与 Command Session 的创建、退出、重置和回收。重点消除数据竞争、阻塞、重复关闭及进程泄漏。

**门禁：** 终端核心集成测试通过，至少在已有实机上完成代表性 CLI/TUI 测试。

### P2 — 原版工具及 Attach

完整注册 13 个 MCP Tools，移植原版 Schema、结果格式和操作行为；实现本地 Attach、Skill 与 CLI。使用 stdio 客户端对原版和 Go 版执行相同调用序列，记录差异。

**门禁：** 工具 Schema 对齐、功能兼容测试通过，未实现或行为不一致的项目有明确记录并修复。

### P3 — 远程 MCP

复用官方 SDK 增加 Streamable HTTP，接入最小认证和访问保护；验证未授权拒绝、请求取消、HTTP 断线重连、存活会话访问及服务退出清理。

**门禁：** 认证保护启用且测试通过前，不允许远程暴露终端服务。

### P4 — 整体验收与交付

运行 Windows 兼容性、并发及资源释放测试；修复差异，交付 Go 二进制、README、Skill、依赖锁定文件和完整验证记录。不得将未执行测试描述为通过。

## 10. 测试与验收矩阵

| ID | 测试项 | 通过标准 |
|---|---|---|
| T01 | MCP Schema | 对固定上游导出的 13 个工具逐项比较名称、参数、默认值、响应类型 |
| T02 | 交互 Shell | cwd、环境变量、交互状态在多次调用间保留 |
| T03 | Command Session | 真实退出状态、退出后最终屏幕、输入拒绝、硬重置正确 |
| T04 | TUI | Vim、Top/htop（适用平台）及 REPL 可交互，Alternate Screen 正常 |
| T05 | Windows | PowerShell、CMD、ConPTY、Resize 与退出清理实机通过 |
| T06 | WSL | 从 Windows 会话进入 WSL，执行命令、交互并退出 |
| T07 | SSH | 在授权测试主机上正常连接、交互和退出；两级嵌套 SSH 保持同一 Session |
| T08 | VT | ANSI、光标、颜色、宽字符、中文、软换行、历史、终端协议应答正确 |
| T09 | 输入 | 控制键、方向键、粘贴模式、鼠标及批量交互与上游一致 |
| T10 | Wait | 三种模式、静默推测、超时、取消和嵌套环境限制正确 |
| T11 | Screenshot | PNG 有效，文字/颜色/光标/高亮位置与文本状态一致 |
| T12 | Attach | 初始回放、实时输出、双向输入、多客户端、Detach 与 Raw Mode 恢复 |
| T13 | 并发 | 同会话操作有序，不同会话可并行，慢客户端不阻塞 PTY |
| T14 | 远程 | 认证、拒绝未授权访问、断线重连及请求取消不销毁终端 |
| T15 | 回收 | Destroy、退出、硬重置、服务关闭后无明显子进程/句柄/Goroutine 泄漏 |
| T16 | 构建 | Windows 目标可构建并完成 Windows 实机验证；Linux/macOS 不在当前验收范围 |
| T17 | 分发 | 无 Node.js 依赖，README 能独立指导启动、连接和 Attach |

测试尽可能复用上游测试场景及输入序列，比较前仅对 PID、时间戳、绝对路径、动态 Session ID 等非语义字段归一化。对于截图使用语义和结构断言；不将字体平台差异误判为协议错误。不得通过放宽断言掩盖实际兼容缺陷。

基本验证命令：`go test ./...`、`go vet ./...`、`go test -race ./...`（平台和 toolchain 支持时）、`go build ./cmd/terminal-use`。所有日志须注明 Windows 版本、架构、Go 版本和依赖版本；只完成编译或未执行实机测试时不得标记为支持。

## 11. 交付及开发约束

最终交付包括完整源码、go.mod/go.sum、许可证及必要第三方声明、README、Skill、Windows 二进制、测试代码和验收记录。上游 MIT 代码或文档如被复制或修改，保留对应版权及许可；第三方库和字体按各自许可证处理。

开发 Agent 必须以本规划为范围约束，先执行 P0；任何必要的依赖变更、行为差异或工程结构调整，均应记录原因、替代方案、验证证据及影响。不要以“未来可能需要”为由增加功能，也不要在没有证据时自行实现已有开源库能够完成的基础机制。

## 12. 参考资料与当前研究限制

- [terminal-use 上游仓库与 README](https://github.com/computer-agent-labs/terminal-use)：功能列表、CLI、等待、Attach、Skill 和原版架构。
- [terminal-use 上游源码](https://github.com/computer-agent-labs/terminal-use/tree/main/src)：开发时须切换至固定提交，不以浮动 main 作为最终基准。
- [xpty](https://pkg.go.dev/github.com/charmbracelet/x/xpty)、[VT](https://pkg.go.dev/tuios.dev/vt)、[Snapshot](https://pkg.go.dev/tuios.dev/vt/snapshot)、[Shot](https://pkg.go.dev/tuios.dev/shot)：候选库文档。
- [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[MCP 官方规范](https://modelcontextprotocol.io/specification/)：协议和传输。

上游已锁定为 `v0.2.1` 对应提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68`。Windows P0 已验收。P1 工作报告记录了终端核心、会话管理及 Windows 实测。下一轮按成品开发计划实现本地工具与 Attach、认证远程接入、Windows 联调和分发。 [P0 最终验收](workdocs/audits/p0-windows-exit-verification.md) · [P1 工作报告](workdocs/building/p1-windows-terminal-core-work-report.md) · [Windows V1 成品开发计划](workdocs/plans/p2-p4-windows-v1-delivery.md)
