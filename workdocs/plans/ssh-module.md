# SSH 连接管理与自动认证扩展规划

- 类型：Plan
- 日期：2026-12-20
- 实施基线：`feat/linux-support`，`6c2f32bb6d7d440910cb2acef4479ca23b5ea62a`
- 依据：用户批准新增独立 SSH 模块，支持预配置密码的自动登录，以及密钥、Agent 和人工认证。
- 相关资料：[V1 规划](../../terminal-use-go-v1-plan.md)、[原生 Linux 适配](linux-native.md)、[共享保活](shared-keepalive.md)、[保活验收](../audits/shared-keepalive.md)、[工作规则](../../RULE.md)。
- 状态：待实现。本文件是扩展范围授权，不代表代码、测试或发布已完成。仅覆盖旧规划中“不新增专用 SSH 工具”的对应限制；其他兼容性和平台约束继续有效。

## 1. 目标与范围

用户预先在 MCP 宿主机配置允许连接的主机、认证方式及必要凭据。Agent 只提供主机别名，即可建立 SSH 交互会话或复用已有会话。已有 SSH 终端仍能由原 Terminal Tools 操作并由人工 Attach，跨 HTTP 客户端重连时复用原 PTY、SSH 进程和远端 Shell 状态。

首版支持 Windows amd64 与 Linux amd64；优先复用宿主机 OpenSSH，不开发 SSH 协议、不重写 PTY/ConPTY、不引入运维平台。新增 SSH 扩展默认关闭，显式提供配置后才注册工具。保持既有 13 个工具及其 schema、默认值、返回契约与无配置启动行为；扩展启用后只增加下述四个工具。不要修改上游 tools.json 基准。

不包含：文件传输工具、远程命令专用工具、主机批量执行、浏览器管理 UI、数据库、自动部署 SSH 密钥、密码采集、特权提升、重启恢复、自动重放远端命令、跨租户隔离、原生 macOS、ControlMaster 多路复用。既有终端仍可按原方式运行 ssh/scp/rsync 等。首版自动密码支持单一目标的普通 password 认证；密码跳板、多因素、keyboard-interactive、口令变更由人工认证处理，不宣称自动支持。

## 2. 架构与现有源码接入

```mermaid
flowchart TD
  A[Agent / MCP client] --> B[MCP Server]
  B --> T[原 13 Terminal Tools]
  B --> S[可选 4 SSH Tools]
  S --> M[SSH Manager: 配置 / 认证 / 会话索引]
  M --> C[Credential Provider]
  M --> O[OpenSSH Launcher / Auth Adapter]
  O --> P[Session Manager]
  T --> P
  P --> V[PTY / ConPTY + VT]
  V --> R[OpenSSH 交互进程]
  P --> H[Attach Hub]
  R --> X[授权远端 SSH Shell]
```

参考最新源码：`internal/mcp/server.go`、`internal/session/manager.go`、`internal/terminal/config.go`、`internal/terminal/config_{linux,windows}.go`、`internal/terminal/wait.go`、`internal/attach/` 与 `cmd/terminal-use/main.go`。

建议新增 `internal/ssh/`（config、credential、manager、launcher、auth、平台适配及测试）和独立 SSH tool schema/handler；共享 Session 创建、Attach 启停与资源回收逻辑。保持依赖单向：MCP → SSH Manager/Session；SSH Manager → Session/认证适配；Session 不依赖 MCP/SSH Manager。凭据提供者应在启动/连接边界使用，不进入普通 terminal.Config、Env、Session descriptor、tombstone、历史记录或 attach 回放。

关键：现有 keep-alive 通过 `config.Command == nil` 判定交互会话，而 `command` 创建的一次性会话可被回收。不能直接用 terminal_create(command="ssh ...") 假装成长期 SSH 会话，也不能仅从 label、屏幕提示符或本地 PID 推断连接。建议引入内部（非公开 schema）的受管交互进程启动描述与生命周期策略，允许直接以 executable + argv 启动 ssh，显式归类为交互会话，复用容量、PTY、屏幕、Attach 与关闭路径。旧 Shell 和 Command 路径保持原语义。开发前核对 spawn/observe/prepare/reset/sweep/close 的完整调用链。

首版不另起一个会话池；同一 Session Manager 仍限制 50 个会话。受管 SSH 会话纳入默认交互保活；关闭保活时遵循原回收策略。不得靠伪造 shell 状态、注入心跳按键、重复 SSH 登录或忽略容量限制实现保活。

## 3. 主机配置

建议启动参数 `--ssh-config <absolute-path>`；不设置时扩展关闭。配置只由宿主机管理员在 MCP 之外编辑；禁止 MCP 工具任意创建主机、指定 ssh 选项、凭据文件路径或传入密码。首版使用 Go 标准库严格 JSON 解码（未知字段报错、拒绝重复主机别名和非法字段），避免增加 YAML 依赖。启动时验证配置，变更通过显式重启加载，不做热重载。实际配置放在仓库之外，README 仅提供无真实秘密的示例。

示例（假数据）：

```json
{
  "version": 1,
  "hosts": {
    "lab-password": {
      "hostname": "192.0.2.10",
      "port": 22,
      "username": "operator",
      "auth": {"type": "password", "password_ref": "lab-password"},
      "server_alive_interval_seconds": 30,
      "server_alive_count_max": 3,
      "connect_timeout_seconds": 20
    },
    "lab-key": {
      "hostname": "192.0.2.11",
      "port": 22,
      "username": "operator",
      "auth": {"type": "key", "identity_file": "/home/operator/.ssh/id_ed25519"}
    },
    "lab-agent": {
      "ssh_config_alias": "lab-via-jump",
      "auth": {"type": "agent"}
    },
    "lab-manual": {
      "hostname": "192.0.2.12",
      "username": "operator",
      "auth": {"type": "interactive"}
    }
  }
}
```

主机可用显式 hostname/username/port 或受信任本地 OpenSSH config alias，两种目标描述不得混用。alias、hostname、username、port、认证类型、超时必须校验，拒绝选项注入、控制字符与以减号开头的目标；不接受任意命令片段。直接模式使用可控配置与参数；alias 模式复用受信任 OpenSSH config（可含 ProxyJump），明确其本地命令执行和跳板配置属于管理员信任边界，禁止 Agent 注入。对安全选项优先级做真实测试。密码模式首版只接受明确目标、禁止自动密码经过未知跳板或 ProxyCommand；不得把目标密码提供给跳板认证。key/agent 模式可复用预先配置且验证过的跳板。

建议默认：端口 22，连接超时 20s（另设总认证超时，例如 60s），ServerAliveInterval=30，ServerAliveCountMax=3；取值范围及超时语义在实现中固定并记录。网络 SSH keepalive 独立于 Session Manager 的 keep-alive。若 OpenSSH 不存在/版本不支持所需能力，给出清楚诊断，不静默使用其他可执行程序。

## 4. 认证与密码存储

| 模式 | 首版行为 |
|---|---|
| password | 从预配置凭据文件读取指定 password_ref，程序内自动登录普通密码服务器 |
| key | 复用管理员配置的私钥路径；有口令且无法通过 Agent 解锁时走人工认证或返回明确状态 |
| agent | 复用宿主机已有 SSH Agent；不默认转发 Agent 到远端 |
| interactive | 复用原 Attach，让用户在本地交互完成密码、MFA、其他提示；不请求用户把秘密发入聊天 |

凭据文件为独立的本地 JSON（示意结构：version=1，passwords 为 ref 到字符串的映射）。建议 `--ssh-credentials <absolute-path>`；启用 password 模式但文件缺失/引用无效时明确拒绝对应连接或启动，统一策略写入 README。不把真实密码、token、私钥或配置副本放在仓库、测试夹具、CLI 参数、MCP 入参/结果、屏幕、截图、Attach 回放、环境变量、日志、异常、临时普通文件或 Session 描述中。读取时校验大小、格式及权限；按连接读取或短时持有，不长期保存明文副本；尽量缩短内存留存，不声称 Go GC 能保证密码彻底擦除。

明文文件是用户批准的初版便利方案，不是加密保险库。Linux 要求文件为当前有效 UID 拥有的常规文件、权限 0600 或更严格，拒绝不可信目录、符号链接及权限检查竞态；Windows 校验当前账户/受信任系统主体的受限 ACL，拒绝可由其他普通账户读写的文件、目录及危险重解析路径。错误信息不回显敏感内容。文件应位于仓库外及私有配置目录。为后续 Windows Credential Manager、Linux 密钥存储等保留 CredentialProvider 接口；本阶段不要求实现保险库或自研加密。自动认证必须允许用户按主机禁用。

**安全边界：** 本项目已经允许 Agent 以服务账户执行任意终端命令，且共享 HTTP token 是同一信任域。相同权限的终端可直接读取该账户能访问的明文文件，也可能调用同一账户的系统凭据服务。文件权限不能隔离同账户 Agent。设计目标是避免凭据在正常 MCP 调用、终端数据流与日志中意外暴露，而非对恶意同权限 Agent 保密。若要求强隔离，另行设计受限执行账户/独立凭据代理及授权边界，本期不承诺。凭据配置、HTTP token 及主机权限仍由用户管理。

## 5. OpenSSH 自动认证技术门禁

优先采用系统 OpenSSH + SSH_ASKPASS 专用辅助程序，密码经受限本地 IPC 在认证时交付，辅助程序只向 SSH 所需的 stdout 返回值，不进入 PTY。可考虑同一 exe 的内部 helper 模式；实际启动方式、OpenSSH 版本及环境变量仅在平台验证通过后固定。必须验证有 PTY 时强制 Askpass 的能力（例如 SSH_ASKPASS_REQUIRE=force 在目标 OpenSSH 上的实际语义）、无图形环境、路径含空格、Windows ssh.exe 与 Linux ssh 的差异。不能只凭 Linux 结果声称 Windows 可用。

辅助程序与凭据服务必须绑定本次连接、预期目标、认证用途和有效期；私有 endpoint、对端身份、一次性/有限请求、失败即撤销、并发隔离。仅凭 prompt 字符串或调用方提供的别名不得发放密码；无法可靠区分 password 与 passphrase、host-key、MFA 等请求时拒绝。通过严格主机密钥验证和受控认证方式缩小触发范围。禁止向任意 TUI/远端 Shell 输出匹配到的 password: 文本自动键入密码，禁止 sshpass -p、把密码放 env 或拼接 shell 命令。不得自动接受未知/变更主机公钥、关闭 StrictHostKeyChecking 或使用空 known_hosts；使用管理员提前验证的 known_hosts，未知主机需在 MCP 之外确认后再试。默认禁止自动 Agent forwarding。

直接以固定 ssh 可执行文件及 argv 启动，不以字符串拼接命令；运行参数、stdout/stderr、错误需检查是否含敏感信息。辅助程序端点在成功、失败、取消、超时与服务关闭时清理；未知密钥、认证失败和网络错误不得自动无限重试或切换到不安全认证模式。

若某平台原生 OpenSSH Askpass 无法满足自动认证及防泄漏测试，不得临时用屏幕匹配自动输密码。先记录实际失败与版本，比较可行的系统 OpenSSH 适配和成熟 Go SSH 库（如 x/crypto/ssh）的独立后端；后者需要重新证明 PTY 请求、双向 I/O、Resize、Attach、退出/关闭、host-key 校验与现有生命周期契约，不能静默替换现有架构。必要时停在对应平台门禁，报告可用范围与待批准替代方案。Windows 自动密码是本规划的目标，不因交叉编译通过就标记实现完成。

## 6. MCP 工具契约

以下是扩展首版契约，独立 schema；不要为同义功能增加工具。参数/结果使用结构化 JSON，禁止包含凭据及凭据文件路径。状态枚举为 connecting、connected、needs_input、disconnected、failed、unknown；connected 必须有可信认证/连接证据（第 7 节）。

| Tool | 参数 | 结果与行为 |
|---|---|---|
| ssh_hosts | 无 | 已配置主机的 alias、非秘密目标信息、认证类型；无密码、私钥路径或 password_ref |
| ssh_connect | host（必填别名）、reuse（默认 true）、label（可选展示）、timeoutMs（可选有界） | sessionId（已创建时）、host、status、reused、可用的人类 Attach 命令、可公开诊断；reuse=true 仅复用同一配置目标的有效受管会话 |
| ssh_list | 无 | 当前受管 SSH 会话及 alias/sessionId/status，必要时 Attach 命令；无屏幕内容和秘密 |
| ssh_disconnect | sessionId（必填） | 仅关闭受管 SSH 会话，返回销毁/已断开状态；不得误关闭普通会话 |

连接执行后通过原 terminal_type/read/press/wait/batch/screenshot/list/destroy 操作。ssh_connect 不是远程命令接口；任意远端 shell 指令仍通过原终端工具运行。reuse=false 明确新建一个独立 PTY 与 SSH 连接（仍受共享容量限制）。不同 SSH 会话的 label 可重复，但不得作为身份索引。并发 reuse=true 同一 alias 用单航班/等价并发策略，避免重复连接；多个别名独立。若同一主机有多个有效连接，规定可预测选择顺序（例如最早创建的有效 sessionId），不误复用 connecting/failed/unknown 作为已确认连接。正在创建时可返回同一 in-flight sessionId 与真实状态。

## 7. 生命周期与状态语义

- 连接身份由管理器维护的配置目标、sessionId、进程代际与认证状态构成；不解析普通 terminal 中用户手动启动的 ssh，不以 SSH 提示符猜测身份。
- 只有受控认证成功/连接建立证据才能标记 connected；OpenSSH 进程存在、屏幕出现 prompt、无输出或 Askpass 已交付密码均不足以证明认证完成。P0 验证是否有可靠且不含敏感信息的本地状态信号；如果后端不能可靠判断，使用 connecting/unknown 并如实说明，禁止虚报 connected。可要求人工确认终端状态，但不自动执行任意远端探针来获取秘密。
- 会话保活、SSH 网络保活、用户 detach、MCP 请求超时/断线分别处理。HTTP 客户端重连在同一服务进程内可以复用有效会话；stdio EOF、HTTP 服务停止、机器重启仍关闭原进程。调用超时与连接任务期限区分，不留下无主进程或 IPC。
- 自动登录期间限制无关输入并防止并发误操作；interactive 允许原 Attach 进行人工输入。认证失败/超时应关闭并释放资源，提供分类诊断（例如 host_key_rejected、authentication_failed、connect_timeout、unsupported_auth、dependency_missing），不回显秘密。
- ssh_disconnect、terminal_destroy、显式 exit、SSH 网络断线、reset、容量回收、服务关闭必须同步索引及 Attach 状态。ssh_disconnect 不触发 shell exit 后的自动复活。受管 SSH 会话不得复活成无关联的本地 Shell 或在未明确 ssh_connect 时重新认证。硬 reset 受管 SSH 首版明确拒绝并提示 disconnect/connect；软 reset 可复用原本地 VT 行为，但不改变连接身份。普通终端原有 tombstone/revival 语义不变。
- 网络断线后远端进程/环境状态不保证恢复，禁止重放此前输入。下一次 ssh_connect 可新建连接，必须标记 reused=false。若仍需远端进程跨网络断线保活，可由用户在服务器侧使用 tmux/screen 等既有工具，非本模块保证。
- 检查锁顺序、连接创建/销毁/认证回调与 Session Manager 及 Attach Hub 的交错；生命周期回调不在持有可能导致重入的管理锁时执行。一个 SSH 会话销毁不影响其他会话，重复断开及关闭可安全处理。

## 8. 实施任务与验收门禁

按可独立验证的变更分批提交。每批遵循 RULE.md，记录 Building/Audit、源码变更、测试命令、环境、失败与未覆盖项；commit 正文引用工作文档。不能为完成进度而降低安全门禁。

### P0 — 现状审计与双平台技术探针

核对现有 13 个工具及 session/terminal/attach 逻辑；在 Linux 与 Windows 真机分别确认 OpenSSH、Askpass、私有 IPC、PTY、退出状态、认证就绪信号、host-key 拒绝及错误分类的实际行为。使用受控本地 OpenSSH 测试服务、临时账号、合成密码和测试密钥，不使用用户真实凭据。记录版本、探针结果、可用/失败机制及设计结论。先完成风险验证再写正式认证实现；Windows 真机缺失时记录阻塞。

### P1 — 配置、凭据与启动适配

实现严格配置解析、凭据 Provider、权限检查、OpenSSH 参数构建、helper 生命周期、认证策略和 secret-redaction 测试。覆盖无配置兼容、路径空格、恶意字段、无效引用、文件权限、拒绝未知主机及非预期 helper 调用。只支持经 P0 验证的路径。

### P2 — SSH 会话管理与工具

实现受管交互进程的显式类型和生命周期、同主机复用、并发控制、状态、Attach、共享保活、断开与清理。增加独立工具 schema，按配置显式注册，保持原 13 个契约；不改第三方 VT 库。用 race、假时钟、容量和失败注入测试。

### P3 — 集成与交付

更新 README、CLI help、打包说明和 bundled Skill（包括原有 Linux 说明滞后问题）；提供无秘密配置示例、人工配置步骤、普通/自动/人工认证例子、Attach 与断线处理、权限检查和安全边界。执行全量回归与 Windows/Linux 真机验收，独立 Audit，记录尚未覆盖项。不要自动发布 release 或修改其他项目。

| 编号 | 验收目标 |
|---|---|
| T01 | 扩展关闭时 tools/list 与上游 13 个工具基准一致；启用时原 13 个不变且增加 4 个 |
| T02 | Linux/Windows 真实 ssh 普通 password 自动认证无需人工输入；正确/错误密码、未知/变更 host key、超时均覆盖 |
| T03 | 密钥、SSH Agent 与人工认证分别真实验证；受信任 key/agent ProxyJump 有可控双跳测试；自动 password 跳板/MFA 明确不支持 |
| T04 | 使用旧 Terminal Tools 执行远端测试命令，验证屏幕、Unicode、Resize、Attach 双向输入、退出与断开 |
| T05 | detach/reattach、两个 HTTP 客户端重连、同主机复用、reuse=false 独立、并发连接无重复；远端 PID/变量/cwd 证明同一有效 Shell |
| T06 | 空闲与容量保护、网络断开、超时/取消、显式 exit、terminal_destroy、硬 reset 拒绝、服务关闭均不误复活、泄漏进程或影响其他会话 |
| T07 | 合成密码不出现在 MCP 请求/响应、屏幕、scrollback、截图、Attach、CLI argv、子进程 env、日志、错误及可观察临时产物；helper 未授权请求拒绝 |
| T08 | 凭据权限、路径及注入校验；已知主机校验不被 OpenSSH 配置或认证模式意外绕过 |
| T09 | 原 Linux e2e/shared smoke、已有 Windows 回归、全量测试/race/vet、双平台无 CGO 构建；明确 Windows 真机与交叉构建区别 |
| T10 | README/Skill/配置示例与实测一致，无真实凭据、无非必要依赖、原 13 工具基准未被篡改 |

基础命令：`go test -race ./...`（支持的实机测试工具链）、`go vet ./...`、`CGO_ENABLED=0 go build ./cmd/terminal-use`、双目标交叉构建、对应平台真实进程测试，以及 `tests/linux/linux-e2e-smoke.py`、`tests/linux/shared-smoke.py` 的现有调用方式。增加受管 SSH 专用集成测试；未提供受控测试目标时明确 skip，不得算作通过。真实 SSH 登录测试必须使用明确授权测试环境。

完成标准：所有目标平台的核心功能与安全验收证据齐全，旧契约回归通过，文档和错误语义一致，所有独立工作有可追踪 commit。未覆盖远程物理主机、真实不可靠网络、跨发行版/物理多账户时如实报告；不自动宣称生产级完整验证。

## 9. 给接手 Agent 的执行指令

在本规划所在分支或从其创建实现分支，先读取 RULE.md、本文件、最新 README、原生 Linux/保活规划和验收记录以及涉及的源码与测试。核对当前 HEAD 与本计划基线的差异。按 P0 → P1 → P2 → P3 实施；优先验证跨平台自动密码认证的可行性和生命周期接入点。若安全或兼容性前提不成立，记录阻塞及备选方案，不以不安全的密码注入或未验证平台承诺绕过。不要改动原 13 个工具的公开契约，不添加无关功能，不使用真实主机密码作为测试数据。每个工作批次按仓库规则记录、验收、提交。

本次仅编制规划，未修改产品源码、未运行 Go 测试、未执行 SSH 登录。上述实现选择为规划约束或待验证方案，不是已有功能声明。
