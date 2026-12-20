# SSH 生命周期接入设计与 P2 开发准备

- 类型：Building（生命周期接入审查与开发准备）
- 日期：2026-12-20
- 审查基线：当前 HEAD `b469d08`，计划基线见 `workdocs/plans/ssh-module.md`
- 范围：只审查 `internal/session`、`internal/terminal`、`internal/attach`、`internal/mcp` 以及启动入口；本次未修改产品源码
- 状态：设计完成，P2 尚未实现
- 验证：未运行 Go 测试、race、vet、构建或真实 SSH 登录；本次只完成源码阅读、调用链核对和文档自检

## 1. 审查结论

现有实现已经把普通 Shell、一次性 command、PTY/VT、Attach 和 MCP 工具串成一条可复用的链路，但没有能够表达“受管 SSH 交互进程”的身份和结束策略。现在的关键判断是：

1. `session.Manager.protected`、`observe`、`Prepare` 和 tombstone 复活都通过 `terminal.Config.Command == nil` 区分交互 Shell 与 command。用 `terminal_create(command="ssh ...")` 会把 SSH 进程放进 command 语义，无法得到正确保活；把 `Command` 留空再把 ssh 写入 Shell 也会丢失进程身份。
2. `terminal.Config` 只能让平台层通过 Shell 及 `-c`/PowerShell `-Command` 启动进程，不能安全表达固定 executable + argv。SSH 不能把命令字符串交给 Shell 拼接。
3. `Prepare` 对普通 Shell tombstone 会自动创建新 terminal，并要求调用方重新发送操作。受管 SSH 进程退出后不能走这条路径，否则会把已断开的 SSH session 变成本地 Shell 或触发未授权的重复登录。
4. Attach Hub 以 session ID 订阅 `Manager.Observe`，在 terminal 替换时重订阅。它可以复用 PTY replay，但当前稳定 endpoint 会继续跟随 tombstone 后的复活；受管 SSH 需要显式的“可输入/已断开/不可复活”状态。
5. `terminal_reset` 先调用 `Prepare`，然后 hard reset 替换 terminal，soft reset 保留当前进程并发送回车。受管 SSH 的 hard reset 必须在启动新进程前拒绝，soft reset 只能对已经建立连接的 live terminal 执行。

因此，P2 的最小方向是为 Session 增加显式的进程 kind、重启策略、生命周期事件和输入门控，为 terminal 增加固定 argv 的启动入口；SSH Manager 负责 alias 索引、认证状态、single-flight 和 broker/launcher 清理。普通 terminal 的公开 schema、`Config` 路径和原有复活语义应保持不变。

## 2. 现有调用链映射

### 2.1 服务启动与关闭

```mermaid
flowchart TD
  A[cmd/terminal-use.run] --> B[session.New KeepAlive]
  B --> C[attach.NewHub(manager)]
  C --> D[mcp.New(manager, defaults, hub)]
  D --> E[embedded tools.json: 13 tools]
  A --> F[stdio/http MCP Run]
  A --> G[signal context]
  G --> H[manager.Close]
  G --> I[hub.Close]
  F --> H
  F --> I
```

- `cmd/terminal-use/main.go:52-106` 解析普通 terminal 选项、创建 `session.Manager` 和 `attach.Hub`，随后调用 `mcp.New`。
- `cmd/terminal-use/main.go:111-130` 在 signal、transport 返回和 defer 路径上都可能触发关闭。当前 shutdown callback 先调用 `manager.Close` 再调用 `hub.Close`，主流程结束时又调用一次 `hub.Close` 和 `manager.Close`；两者必须保持幂等。
- `internal/session/manager.go:80-103` 创建 sweeper；`Close` 在 `manager.mu` 下标记关闭、关闭 stop 和每个 session 的 retired channel，释放锁后逐个 `term.Close`，最后等待 sweeper 和 cleanup wait group。
- 扩展启用时，SSH Manager 应在 MCP 工具注册前完成配置校验；关闭时必须先停止新的 SSH 请求，再关闭 broker、SSH 索引和 Attach endpoint，最后等待 Session Manager 的 terminal 清理。回调不得在 `manager.mu` 或 session 的操作串行化通道上重入。

### 2.2 普通 terminal_create

```text
MCP terminal_create
  -> mcp.Server.create
  -> session.Manager.Create
  -> normalizeConfig
  -> terminal.Start
  -> platform commandFor + PTY/ConPTY
  -> newSession + m.observe
  -> attach.Hub.Start(sessionID)
  -> waitReady（仅 Command == nil）
  -> descriptor/list/人类 Attach 命令
```

- `internal/mcp/server.go:39-61` 只从嵌入的 `tools.json` 解码并注册 13 个既有工具，当前没有可选工具集或 SSH Manager 参数。
- `internal/mcp/server.go:140-177` 直接把 MCP 参数映射为 `terminal.Config`，创建成功后立即启动 per-session Attach listener；交互 Shell 才执行 `waitReady`。
- `internal/session/manager.go:258-308` 由 `createGate` 串行化创建，先做容量预检，释放 manager 锁后启动 terminal，重新加锁分配 ID、执行 eviction、写入 sessions，再启动 observe goroutine。被 eviction 的 terminal 在锁外关闭。
- `internal/terminal/terminal.go:44-86` 通过 `commandFor` 得到 `exec.Cmd`，平台层分别创建 Unix PTY 或 Windows ConPTY，并启动 read/write/wait goroutine。

受管 SSH 不应复用 `terminal_create` 的 command 字段。SSH Manager 应调用新增的受管创建入口，交给 terminal 层固定 executable + argv；创建仍使用同一个 50 session 容量门禁和同一 PTY/VT 实现。

### 2.3 每个 session 的读写、等待和复活

```text
terminal_type/press/scroll/click/batch/resize/wait/screenshot/read
  -> mcp.Server.prepare
  -> session.Manager.Prepare
  -> session.Session.View 或 Use
  -> terminal.Terminal API
```

- `internal/mcp/server.go:282-325` 的 `prepare` 是所有 per-session MCP 工具的共同入口。它收到普通 Shell tombstone 时会调用 `Prepare` 复活并返回提示，调用方随后重发操作；command session 退出时则保留最终屏幕并拒绝输入。
- `internal/session/manager.go:337-442` 的 `Prepare` 先看 live session；看到普通 Shell已经退出时会创建新 terminal，删除 tombstone，并以同一 session ID 返回新实例。
- `internal/session/manager.go:462-506` 的 `Use` 先取得 session 的 `op` token，再检查 manager/session 身份，释放 manager 锁后执行 terminal 回调；它是 session 内输入和变更操作的串行化边界。`View` 只返回当前 terminal，不阻塞输入。
- `internal/terminal/terminal.go:218-257` 的 `Write`、`Wait` 以 terminal 的 done/stopWrites 通道判断结束；`Close` 在锁外终止进程并等待输出 drain。`Terminal.Done` 表示进程已回收、PTY 已关闭且输出已 drain。
- `internal/mcp/input.go:149-195` 的 reset 先 `prepare`，hard reset 调 `Session.HardReset`，soft reset 在 `Session.Use` 中执行 `Perform` + `Terminal.SoftReset`。

P2 应让 `prepare` 按 session kind/policy 分支：managed SSH 的 live session 正常读写；connecting 阶段只允许认证控制面；needs_input 阶段允许明确的人工 Attach 输入；disconnected 只保留只读最终 screen，不自动创建新 terminal。

### 2.4 Observe、退出、容量回收和 tombstone

- `internal/session/manager.go:194-235` 当前只把 `KeepAlive && Command == nil` 视为 protected；容量满时从非 protected session 中选最老者，`retireLocked` 删除 live map、关闭 retired channel、写入 tombstone，然后在锁外关闭 terminal。
- `internal/session/manager.go:310-335` 的 observe goroutine 监听输出 activity 和 terminal.Done。只有 `Command == nil` 的 terminal 退出才会被 retire；command 退出仍留在 live map 以便读最终屏幕。
- `internal/session/manager.go:617-653` 的 `List` 返回当前 live descriptors；`Tombstones` 会复制最终 screen 和退出结果，并清空返回值中的私有 config。
- `internal/session/manager.go:655-685` 的 `Sweep` 跳过 protected session，对其余 session 按 idle time retire，再在锁外关闭 terminal。

managed SSH 必须用显式策略替换这些 `Command == nil` 判断。建议进程退出时保留 live session 和最终 terminal 状态为 `disconnected`，这样 `read`/`screenshot` 可以继续使用最终屏幕，输入返回明确的 disconnected 错误；普通 Shell 的 tombstone revival 不适用于该 kind。若 disconnected session 之后因 idle 或容量被 retire，tombstone 也必须带有不可复活 kind，`Prepare` 只能返回不可恢复错误，不能重放原 SSH argv 或凭据。

### 2.5 Attach 链路

```text
MCP create / ssh_connect
  -> attach.Hub.Start(id)
  -> PipePath(pid, id) + ListenLocal
  -> pipeServer.run / watch
human attach client
  -> dialAttach
  -> readInput: Observe -> Session.Use -> Terminal.Write/Resize
  -> writeOutput: Observe -> SubscribeOutput -> snapshot.Replay + NextUntil
```

- `internal/attach/server.go:44-75` 只要 `Manager.Observe` 报告 ID known，就创建稳定的 per-session listener；这包含 live session 和 tombstone。
- `internal/attach/server.go:121-177` 的 watch 监听 manager 的 `changed` channel；ID 不再 known 或 manager 出错时停止 listener。
- `internal/attach/server.go:190-227` 的 readInput 在每一帧重新 `Observe`，用 `Session.Use` 串行化 Data，Resize 走 `Session.Resize`。当前 `Terminal.Write` 返回 `ErrClosed` 时会被忽略，不能表达 SSH 的认证输入门控或永久断开。
- `internal/attach/server.go:229-310` 的 writeOutput 在 terminal 替换时关闭旧 subscription、重新 capture snapshot，并以 `OutputSubscription.NextUntil(changed)` 跟随生命周期；terminal=nil 时等待 changed。
- Linux listener 使用当前 UID、0700 runtime directory 和 0600 Unix socket；Windows listener 使用当前账户 SID 的 named pipe ACL（`internal/attach/listener_linux.go:41-70,271-365`、`listener_windows.go:11-23`）。这些既有本地访问边界可复用，不能被 SSH helper endpoint 替代。

Attach 的 P2 交互约束：

1. endpoint 继续按 session ID 复用，不在 Attach 命令中放 host、认证参数、SSH argv 或凭据。
2. `connecting` 的自动 password 会话不开放人工 Data；自动认证完成后才返回可用 Attach 命令。`interactive` 或 `needs_input` 会话由 SSH Manager 显式打开人工输入门，Attach 才能写入 PTY。
3. 认证完成后 Attach 使用现有 snapshot/replay 和双向 Data/Resize。Detach 只断开客户端，不关闭 SSH session。
4. SSH 进程退出后可先发送最终 screen，再让 Attach 进入只读断开状态并结束连接；不能借由 Attach 触发普通 Shell revival。`terminal_destroy`、服务关闭、容量清理和显式 `ssh_disconnect` 必须停止 endpoint 或让 endpoint 明确结束。

## 3. 受管交互进程需要的最小 API 变化

以下是建议的最小内部 API；名称可在实现时微调，但语义必须保留。既有 `Manager.Create(terminal.Config, ...)`、`terminal.Start(Config)` 和 13 个 MCP schema 不需要被 SSH 参数污染。

### 3.1 terminal：固定 executable + argv 的启动描述

新增一个不经过 Shell 的内部启动入口，例如：

```go
type ProcessSpec struct {
    Executable string
    Args       []string
    Cwd        string
    Env        map[string]string // 只允许非秘密环境
    Cols, Rows int
    Scrollback int
    Theme      string
    Interactive bool
}

func StartProcessSpec(spec ProcessSpec) (*Terminal, error)
```

要求：

- Linux 使用 `exec.Command(spec.Executable, spec.Args...)` 后沿用现有 PTY 启动、进程组终止、输出 drain 和 resize；Windows 使用现有 ConPTY `StartProcess` 路径，不把 `Args` 重新拼成 Shell 字符串。
- `Interactive` 显式替代 `Config.Command != nil` 对 `Terminal.IsCommand` 的推断。普通 `Start(Config)` 保持当前行为；managed SSH 为 interactive。
- 该入口只接收经过 P0/P1 验证的 executable、argv 和非秘密环境。Askpass 的一次性 capability、broker endpoint、密码和私钥内容不能放进 Session Config、descriptor、tombstone 或 session history。若启动时需要临时 helper 环境，应通过一次性 launcher 闭包传入并在生命周期结束时清理，不把该闭包或环境复制到复活数据。
- `ProcessSpec` 不支持 command string、shell flag、任意 SSH option 或任意 env 文件。SSH Manager 负责先构造固定 argv，再调用此入口。

### 3.2 session：显式 kind、策略和受管创建

在 `session` 包增加内部类型：

```go
type Kind uint8 // local-shell, local-command, managed-ssh
type RestartPolicy uint8 // shell-revive, never
type InputMode uint8 // open, managed, closed

type ManagedCreate struct {
    Label        string
    Kind         Kind
    Restart      RestartPolicy
    Start        func(context.Context) (*terminal.Terminal, func() error, error)
    InputMode    InputMode
}

func (m *Manager) CreateManaged(context.Context, ManagedCreate) (*Session, error)
```

实现约束：

- `CreateManaged` 复用 `createGate`、容量检查、ID 分配、`newSession`、observe 和 Attach 使用的同一个 terminal 指针；`Start` 只负责一次实际启动，返回的 cleanup 在失败、退出、destroy、evict 和 manager close 路径均幂等执行。
- Session 内保存 `Kind`、`RestartPolicy`、输入模式和已脱敏的展示信息；不要保存 `Start` 闭包可捕获的秘密到 `Tombstone` 或对外 descriptor。managed SSH 的 `RestartPolicy` 固定为 `never`。
- `protected` 改为基于 policy/kind 判断，而不是检查 `Config.Command`。keep-alive=true 时 managed SSH 与交互 Shell 一样受保护；keep-alive=false 时按既有 idle/LRU 策略处理。网络 `ServerAliveInterval/CountMax` 仍只是 SSH argv，与 Session Manager keep-alive 分离。
- `Prepare`、`observe`、`HardReset`、`Sweep` 和 tombstone 分支都改为检查 kind/policy。managed SSH 退出后不得创建新 terminal、不得自动认证、不得回放输入；live disconnected session 可供只读调用，输入和 hard reset 失败。
- 新增 `Session.UseInput(ctx, source, fn)` 或等价的输入门控入口。`mcp` 输入工具和 Attach Data 都经此入口；`View`、read、screenshot 和输出订阅不应被认证阶段的输入门控阻塞。`Resize` 是否允许在 connecting 阶段要由同一 policy 明确，而不是靠调用方猜测。

### 3.3 session：生命周期事件或 callback

SSH Manager 必须能可靠知道以下事件：process exited、destroyed、evicted/idle-killed、hard/soft reset、manager close，以及 session 的 terminal generation 变化。建议增加一个 manager 级 `LifecycleSink`，事件在释放 `manager.mu` 后异步/同步通知，至少包含：

```go
type LifecycleEvent struct {
    SessionID int
    Kind      Kind
    Generation uint64
    State     State
    Reason    string
}
```

回调契约：

- 不在 `manager.mu`、`Session.op` 或 terminal 的 VT 锁内执行；回调可以调用 `Destroy`、Attach remove 或 SSH Manager 的索引操作。
- 事件带 generation，旧 terminal 的 Done 回调不能覆盖 hard reset 或新实例的状态。
- 事件发送不能阻塞 terminal 退出和 manager shutdown 无限期；关闭时要停止接收新事件，并等待已注册的 cleanup 完成。
- `Destroy`、重复 destroy、terminal 自然退出和 Close 产生的重复事件必须幂等。SSH Manager 以 session ID + generation 更新 alias 索引，不能用 PID 或屏幕提示符推断身份。

### 3.4 descriptor/Attach 的最小可见状态

现有普通工具的文本输出应保持兼容；内部 descriptor 可以增加 `Kind`、`State` 和 `InputMode` 字段。managed SSH 的 MCP 结果只由 SSH Manager 生成，`terminal_list` 继续保持旧文本兼容，除非另有明确新增字段契约。

Attach 需要一个只读状态查询或 `Session.UseInput` 的统一错误，例如 `ErrInputGated`、`ErrDisconnected`、`ErrNotManagedSSH`。不要让 Attach 包导入 SSH 包；它只依赖 session 的通用状态和输入能力。

## 4. 锁、清理、保活、Attach、Reset 的交互设计

### 4.1 建议的锁顺序

保留当前“先 session `op`，再短暂持有 `manager.mu`，释放后调用 terminal”的结构：

```text
Session.op -> manager.mu -> terminal 内部锁
```

实际调用中 `manager.mu` 只能保护 map、状态、generation 和时间字段；不得在该锁内执行：

- `terminal.Close`, `terminal.Wait`, `terminal.Screen`, PTY I/O 或启动外部进程；
- SSH broker 请求、Askpass IPC、host-key/认证等待；
- SSH Manager callback、Attach `Remove`/`Close` 或任何可能回到 Manager 的调用。

创建和 hard reset 继续采用现有两阶段模式：锁内检查和预留，锁外启动新 terminal，锁内用 generation 校验后交换指针，锁外关闭旧 terminal。受管 SSH hard reset 在交换之前直接返回 `managed SSH sessions require ssh_disconnect and ssh_connect`，所以不会启动第二个 SSH 进程。

### 4.2 创建、认证和取消

1. `ssh_connect` 先在 SSH Manager 的 alias 索引上做 single-flight。`reuse=true` 对同 alias 的 `connected` 返回现有 session；`connecting` 返回同一个 in-flight 结果；`failed`、`unknown`、`disconnected` 不作为有效复用目标。
2. 获得 single-flight 后校验 host 配置、固定 OpenSSH argv、known_hosts 和凭据 provider，再调用 `CreateManaged`。session 一创建就计入共享 50 个容量，不能先在 manager 外启动无主 SSH 进程。
3. 创建期间只允许连接任务写入认证控制通道。自动 password 模式的 PTY/Attach 输入保持 gated；interactive 模式可将状态设为 `needs_input`，再开放人工 Attach。MCP 请求超时只取消等待，不遗留 SSH、broker 或 helper；如果连接没有被转移给有效 session，必须立即 destroy/close。
4. `connected` 只在 P0 证明的受控连接证据成立后返回。OpenSSH 进程存在、屏幕出现 prompt、发送过 Askpass 密码都不足以单独标记 connected；证据不足时返回 connecting/unknown/needs_input，并清楚诊断。
5. 成功、认证失败、host-key 拒绝、超时、取消和服务关闭都走同一个 cleanup。密码不进入 terminal 输出、Attach replay、descriptor、MCP result、argv、环境、日志或错误文本。

### 4.3 进程退出、网络断线和清理

- SSH 进程的 `Terminal.Done` 由 Manager observe 处理，先在锁外取得最终 result/screen，再在锁内确认 session/generation 仍匹配并设为 disconnected，最后在锁外运行 broker/launcher cleanup 并发出 lifecycle event。
- managed SSH 不进入普通 Shell `shell-exit` 自动复活。下一次 `ssh_connect` 创建新 session 或新 generation，必须返回 `reused=false`；不得重放过去的 terminal 输入。
- `ssh_disconnect` 先在 SSH Manager 索引上标记 closing，阻止新的 reuse/输入，再调用 Manager.Destroy；Destroy 在锁外 `term.Close`，随后 cleanup 和 Attach endpoint 关闭。重复 disconnect 对已经 disconnected/destroyed 的同一 managed ID 只能返回幂等状态。
- `terminal_destroy` 是通用工具，必须识别 managed kind 并发出事件，让 SSH Manager 删除 alias 索引和关闭 helper。普通 terminal 不能被 `ssh_disconnect` 误关闭，SSH session 不能被 alias 索引遗漏。
- capacity eviction、idle sweep、manager close 与自然退出必须都执行同一 cleanup。`term.Close` 已经是幂等等待输出 drain 的边界，但 SSH broker/IPC cleanup 也必须有 `sync.Once` 或等价保护。

### 4.4 keep-alive 与容量

- `KeepAlive=true` 时 managed SSH 作为受管交互会话 protected，不能被 idle sweep 或容量 LRU 选择；若 50 个 live session 全 protected，创建返回容量错误，不能偷偷降级或复用不同 alias。
- `KeepAlive=false` 时 managed SSH 按现有 `activity` 和 `IdleKill` 回收，回收事件必须把 alias 索引置为 disconnected/removed，并关闭 Attach 和 broker；不得让下一次普通 terminal tool 触发复活。
- `activity` 仍由 terminal 输出和 session 操作更新。SSH 网络 keepalive 只通过已验证的 OpenSSH 参数工作，不向 PTY 注入按键，不依赖屏幕输出制造活动。
- connecting session 也占用容量并必须有有界期限；single-flight 失败时释放容量和索引，不能留下无法销毁的 in-flight entry。

### 4.5 Attach 与输入门控

- `Hub.Start` 可继续按 session ID 建立稳定 endpoint，但 SSH Manager/通用 session state 必须在返回 Attach 命令前设置正确的 `InputMode`。
- `writeOutput` 继续使用 `SubscribeOutput`、snapshot replay 和 `changed` channel。terminal generation 变化时以 generation/当前 terminal 二次确认，避免把旧 SSH 输出发送到新 terminal。
- `readInput` 的 Data 经过 `UseInput`；`managed`（自动认证控制中）返回 gated，`open` 才写入，`closed/disconnected` 结束客户端或返回明确错误。Resize 应单独定义，不能因为允许 Resize 就默认为允许 Data。
- interactive/MFA 场景的人工 Attach 不会把密码放进 MCP 请求；它只是把用户本地输入送入 PTY。自动 password 场景不能同时接受人工 Data，避免人工输入与 Askpass broker 竞态。
- SSH 退出后最终 screen 可以供 MCP read/screenshot，也可以通过 Attach replay 一次；之后 Attach 不能观察到普通 Shell revival，也不能因为 stable endpoint 仍存在而重启连接。

### 4.6 Reset

| 操作 | live connected managed SSH | connecting / needs_input | disconnected | 说明 |
|---|---|---|---|---|
| soft reset | 允许，保持同一 SSH 进程和 session identity | 拒绝 | 拒绝 | 只清 VT 并发送 CR；认证阶段不能注入 CR |
| hard reset | 拒绝 | 拒绝 | 拒绝 | 返回 disconnect/connect 指引，不启动新 ssh |
| read/screenshot | 允许 | 允许已产生的非秘密屏幕 | 允许最终屏幕 | 不触发 `Prepare` 复活 |
| type/press/batch/click | 允许，按普通输入串行化 | 仅明确的人工 input gate | 返回 disconnected | 自动认证期间不接受无关输入 |
| resize | 允许 | 由输入/认证策略单独决定 | 返回 disconnected 或只读尺寸 | 不得替换 terminal |

`mcp.prepare` 需要知道 managed kind，不能先把 disconnected session 送到普通复活分支。`terminal_reset` 的 MCP 错误文本也要避免暗示 hard reset 会重新运行 SSH。

## 5. Linux 与 Windows 适配风险

### Linux

- 现有 PTY 路径在 `internal/terminal/terminal_linux.go` 中使用 `creack/pty`，并处理非阻塞 master、pidfd/进程组终止、PTY read drain 和 resize。SSH 的 `-tt`、远端 shell 退出和本地 `Terminal.Done` 的先后关系要在真实 loopback `sshd` 中验证，不能仅用本地进程存在判断连接状态。
- Askpass 的实际强制语义、无 `DISPLAY` 环境、helper 路径含空格、Unix socket 权限和 endpoint 清理必须单独测。当前 P0 记录显示本机有 OpenSSH/sshd，但没有系统 askpass；这不是自动 password 已可用的证据。
- helper IPC 应放在受信任的 0700 runtime 目录，校验当前 UID、socket identity 和一次性 capability；不能复用 Attach socket，也不能把密码放在环境或命令行。
- Linux Attach 已有 UID、0700/0600 和 stale socket identity 校验，可以复用其边界；SSH broker endpoint 还需独立的连接 nonce、用途、目标摘要和过期检查。
- OpenSSH alias/ProxyJump 会引入管理员配置中的本地命令执行边界。password 模式应禁止未知跳板/ProxyCommand；key/agent 模式的受信跳板需另做真实测试。

### Windows

- `internal/terminal/config_windows.go` 目前根据 Shell 名称构造 PowerShell/cmd 参数，`internal/terminal/spawn_windows.go` 通过 ConPTY `pty.Spawn(cmd.Path, cmd.Args, ...)` 启动。新增 ProcessSpec 必须直接保持 `cmd.Path` 和 `cmd.Args`，不能经过 PowerShell 或 cmd 的二次 quoting。
- ConPTY 的 SSH Askpass/PTY 行为不能由 Linux 结果推导。必须在 Windows amd64 真机上确认 `ssh.exe` 在有 ConPTY 时是否实际调用 `SSH_ASKPASS_REQUIRE=force` helper、无图形环境是否工作、路径含空格是否工作，以及进程/pipe 句柄是否在成功和失败后释放。
- Windows helper 需要 Named Pipe 或等价受限 IPC，并校验当前账户/受信任系统主体 ACL、pipe instance、连接 nonce、调用次数和过期时间；不能只依赖 Attach named pipe 的 ACL。路径重解析、ACL 继承和其他普通账户可读写的风险必须有实机 fixture。
- Windows 现有 Attach client/server 只处理 named pipe 连接、console mode、UTF-8 和输入读取。它不提供 SSH 认证状态或 input gate；P2 只能通过 session 通用 API 解决，不能让 Attach 包直接依赖 Windows SSH 实现。
- 交叉编译只能证明 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build`，不能证明 ConPTY、`ssh.exe`、Askpass、Named Pipe ACL、进程退出和清理。没有 Windows 真机及授权服务端时，Windows 自动 password 仍是 blocked。

### 两个平台共同风险

- `connected` 状态缺少安全、非秘密的本地信号时不能靠 prompt/屏幕猜测；应把 P0 的证据门禁作为 SSH Manager 的状态输入。
- 密码 provider、broker、helper 和 terminal 的并发取消容易形成“terminal 已退出但 broker 未清理”或“连接请求已超时但 in-flight 仍可复用”的泄漏；所有路径都必须绑定 generation 和 idempotent cleanup。
- 远端网络断线后不能假设远端 Shell、cwd、变量或 PID 仍可恢复；不重放此前输入，不自动切换认证方式，不无限重试。

## 6. P2 实现拆分

P2 的每个子批次都应有独立 Building/Audit 记录和 commit，commit 正文引用本文件路径。下面的顺序使生命周期契约先于 MCP 表面工具：

### P2-a：Session kind/policy 与事件边界

交付：`Kind`、`RestartPolicy`、`InputMode`、managed create、descriptor 内部状态、generation、lifecycle event/sink；将 `protected`、`observe`、`Prepare`、`Sweep`、`Destroy`、`Close` 和 reset 分支从 `Command == nil` 改为显式策略。

门禁：普通 Shell/command 语义不变；managed session 退出后不可复活；事件在锁外回调；重复退出/destroy/close 幂等；无秘密进入 descriptor/tombstone。

### P2-b：Terminal ProcessSpec 启动适配

交付：固定 executable + argv 的 `ProcessSpec` 启动入口，Linux PTY 和 Windows ConPTY 共用生命周期处理；保留 `terminal.Start(Config)` 兼容路径；为 launcher 提供一次性 cleanup 边界。

门禁：argv 不经过 shell 拼接；cwd、非秘密 env、尺寸、resize、退出码和 output drain 与既有 terminal 一致；Windows 先通过真实 runtime 门禁再声明可用。

### P2-c：SSH Manager 会话索引与 single-flight

交付：alias → session ID/generation/status 的索引；`reuse=true/false`、connecting 复用、失败清理、显式 disconnect；只接受配置 alias，不接受命令、SSH options、凭据或路径。

门禁：同 alias 并发只创建一次；不同 alias 独立；failed/unknown/disconnected 不被当作 connected；退出、destroy、evict、close 都删除或更新索引；状态不由 label/PID/prompt 推断。

### P2-d：Attach input gate 与断开语义

交付：Attach Data 经过通用 `UseInput` 或等价门控；connecting 自动认证禁止人工输入，interactive/needs_input 允许人工 Attach；disconnected 只读 replay 后结束；destroy/close/remove 关闭 endpoint。

门禁：Linux UID/socket 和 Windows SID/pipe ACL 回归；detach 不关 session；重连仍观察同一 live terminal；旧 generation 输出/输入不会串到新 terminal；Attach 不触发 SSH 复活。

### P2-e：Reset、普通 terminal tools 与 SSH tools 接入

交付：MCP `prepare`、read/write/wait/screenshot/batch/reset 识别 managed state；hard reset 拒绝；soft reset 仅 connected live 可用；增加独立 `ssh_hosts`、`ssh_connect`、`ssh_list`、`ssh_disconnect` 注册层，保持无配置时原 13 个工具列表不变。

门禁：普通 terminal schema、默认值、文本语义和无 SSH 启动回归不变；SSH 结果不含秘密/路径；`ssh_disconnect` 不能关闭普通 session；`terminal_destroy` 能正确通知 SSH Manager。

### P2-f：失败注入、资源清理和平台证据

交付：连接超时/取消、错误密码、host-key 拒绝、进程异常退出、网络断线、容量满、服务关闭、重复断开和 broker/helper 清理的集成证据；Linux 与 Windows 平台矩阵分开记录。

门禁：任何失败都不留下进程、PTY、Attach listener、broker endpoint、single-flight entry 或敏感临时产物；未有 Windows 真机证据的部分明确标记 blocked。

## 7. P2 测试用例清单

以下是实现后应新增或补充的测试用例；本次没有执行它们。

### Session 生命周期与并发

- managed session 创建使用共享 ID 分配和 50 个容量限制；keep-alive=true 时受保护，全部受保护时返回 `ErrCapacity`；keep-alive=false 时按 idle/LRU 回收。
- managed process 正常退出、非零退出、PTY 读错误和 `terminal.Close` 后都变为 disconnected，不创建新 terminal，不改变 alias 到别的 ID。
- `Prepare`、所有普通输入工具和 Attach 对 disconnected managed session 都不复活；read/screenshot 仍能读最终 screen；hard reset 返回明确拒绝。
- connected session 的 soft reset 保持同一 PID、session ID、alias 和 SSH generation；connecting/needs_input/disconnected 的 soft reset 拒绝。
- 同 alias 10/50 个并发 `reuse=true` 只启动一个 launcher；所有调用得到同一 in-flight 或 connected session；launcher 失败后下一次可以新建且不复用失败状态。
- `reuse=false` 每次创建独立 ID、PTY、generation 和 SSH 进程；两个 alias 不互相影响。
- 旧 terminal generation 的 Done/cleanup 事件不能覆盖 hard reset 后的新 generation；重复 exit、destroy、disconnect 和 Close 不 panic、不重复 cleanup。
- capacity eviction、idle sweep、`terminal_destroy`、`ssh_disconnect`、manager close 都能释放 terminal、broker、alias 索引和 Attach 状态。

### 输入、Attach 与 Reset

- 自动 password 的 connecting session：MCP type/press/batch 和 Attach Data 均返回 gated；helper 仍可完成认证；密码不进入 terminal screen 或 subscription。
- interactive/needs_input session：人工 Attach 可以输入认证提示；Detach 后 SSH session 仍存活；再次 Attach 能 replay 当前屏幕并继续输入。
- connected session：MCP input、Attach Data、Resize 按 session `op` 串行化；并发 reset/resize/输入不把数据写入旧 terminal。
- SSH 进程退出：MCP read/screenshot 读到最终 screen；Attach 最多 replay 最终输出后结束；后续 Attach、Prepare 和 terminal tool 不触发 shell revival。
- `terminal_destroy` 关闭对应 Attach listener；其他 session 的 listener、subscription、输出和输入不受影响。
- Linux attach 使用错误 UID、错误 socket mode、替换 socket identity 时拒绝；Windows attach 使用错误账户/ACL 时拒绝。两端都测试路径含空格的 SSH 配置/known_hosts/helper 路径。

### SSH 状态、认证和安全边界

- `ssh_hosts`/`ssh_list` 只返回 alias、非秘密目标摘要和 auth type；不返回 username、private key path、known_hosts path、password_ref、credentials path、argv 或屏幕。
- `ssh_connect` 只接受已配置 alias；额外字段、命令、SSH option、路径、凭据和 alias 注入均拒绝。`timeoutMs` 取消等待时无主进程和无主 IPC。
- connected 需要 P0 认可的受控证据；prompt、PID、无输出和 Askpass 已调用都不能单独变成 connected；证据缺失返回 connecting/unknown/needs_input。
- 正确/错误密码、未知/变更 host key、host-key 先于密码交付、超时、取消、helper 未授权/过期/重复请求和并发两个连接均有分类结果。
- 合成密码扫描 MCP request/response、terminal screen/scrollback、screenshot、Attach replay、CLI argv、子进程 env、日志、错误和临时文件；任何命中都失败。
- broker/helper 在成功、失败、认证取消、连接超时、进程退出、disconnect、服务关闭和重复 cleanup 后都不存在可用 endpoint；不会自动无限重试或降级认证。

### 平台和旧契约

- Linux 原生：OpenSSH/sshd、PTY、Askpass force、无 DISPLAY、Unix IPC、0600/UID、known_hosts、resize、Attach、断线和退出 drain。
- Windows 原生：`ssh.exe`、ConPTY、Askpass force、无图形环境、Named Pipe/ACL、路径空格、句柄/进程清理、Attach、断线和退出 drain。
- 交叉编译只作为编译检查记录，不计入任何 runtime 通过条件。
- 无 `--ssh-config` 时 `tools/list` 与嵌入 `tools.json` 的 13 个工具名称、顺序、schema、描述和默认值保持一致；启用时只追加四个 SSH 工具。
- 既有 Linux/Windows terminal、Attach、keep-alive、reset、HTTP/stdio 行为回归；真实 SSH 测试没有授权目标时标记 skip/blocked，不标记通过。

## 8. 开发前阻塞与未完成事项

- 当前 Linux P0 记录显示系统没有可复用的 `ssh-askpass`，尚未完成受控 password broker、`SSH_ASKPASS_REQUIRE=force`、无图形环境和密码不泄漏验证；自动 password P1/P2 不能据此开始。
- Windows 尚未有本轮的 `ssh.exe` Askpass force、ConPTY、Named Pipe ACL 和授权服务端完整证据；交叉构建不能解除阻塞。
- 连接完成的可信状态信号、SSH 断线分类以及 Attach 在 needs_input/connected/disconnected 间的确切交互需要在 P0/P1 先固定，再实现 P2 工具状态。
- 本文提出的是接入设计和实现边界，不表示 `managed-ssh`、SSH Manager、四个 SSH 工具或自动认证已经存在。
