# SSH 当前提交审查

- 类型：Audit
- 日期：2026-12-20
- 审查仓库：`/home/yeecean/my-github/terminal-use-go`
- 审查提交：`de134bb`、`84121ba`、`72dbf89`、`d909ad9`、`5b383f0`
- 当前 HEAD：`5b383f0`（`feat/linux-support`）
- 依据：`RULE.md`、`workdocs/plans/ssh-module.md`、相关 SSH Building 文档

## 范围结论

当前批次提供了严格 JSON 配置解析、固定 OpenSSH argv、固定 executable + argv 的 PTY 启动入口、managed SSH Session 基础生命周期，以及可选的四个 SSH MCP 工具。密码自动登录仍被明确阻止；当前实现不能宣称自动 password、SSH 连接成功状态或 Windows 原生运行通过。

## 已执行验证

| 命令 | 结果 |
|---|---|
| `git status --short --branch` | 通过；审查前工作树干净，分支相对 origin 为 ahead 9 |
| `git diff --check` | 通过 |
| `go test -race ./...` | 通过；全部包通过（结果来自 Go cache） |
| `go vet ./...` | 通过 |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/terminal-use-go-linux ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-go-windows.exe ./cmd/terminal-use` | 通过；仅交叉构建 |

补充核对：`internal/mcp/tools.json` 未被五个提交修改，包含原有 13 个工具；`internal/mcp/tools_ssh.json` 包含且仅包含 `ssh_hosts`、`ssh_connect`、`ssh_list`、`ssh_disconnect` 四个工具。

## 发现的问题

### A1 — 自动 password 路径未实现，PasswordGate 不是可交付的连接门禁

- 位置：`internal/ssh/credential.go:233-264`、`internal/ssh/launcher.go:200-203`、`internal/mcp/ssh.go:174-176`
- `PasswordGate` 只是调用方传入的 `func(Host) bool`，没有连接 nonce、目标绑定、用途绑定、有效期、一次性消费或失败撤销。
- `CredentialProvider.PasswordFor` 没有接入 SSH launcher、Askpass broker 或 MCP 连接流程；`ssh_connect` 对 password host 直接返回 `unsupported_auth`，不会创建 Session。
- `sshpass`、argv、环境变量和 PTY 自动输入路径均未使用，当前实现因此是 fail closed，但 password 功能尚未完成。
- 结论：自动 password 是当前范围的阻塞项，不能按配置中的 `automatic:true` 宣称可用。

### A2 — known_hosts 和 identity_file 只做路径字符串校验，没有文件信任边界检查

- 位置：`internal/ssh/config.go:126-129`、`internal/ssh/config.go:249-259`、`internal/ssh/launcher.go:172-186`
- `known_hosts_file` 与 `identity_file` 只要求绝对、规范、无控制字符路径；没有检查常规文件、符号链接、所有者、权限、父目录或打开后的文件身份。
- `CheckPrivateFile` 只用于 credentials 文件；非 Linux 直接返回 `ErrUnsupportedPlatform`，没有 Windows ACL 实现。
- `StrictHostKeyChecking=yes` 和显式 known_hosts 使缺失或未知 host key 通常 fail closed，但无法证明管理员预验证的 host key 文件和私钥文件不会被不可信路径替换。
- 结论：Linux 文件信任检查和 Windows ACL 检查仍未满足 SSH 规划的门禁，Windows 不能据此宣称安全可用。

### A3 — 配置的连接/认证超时没有作用于实际 SSH 生命周期

- 位置：`internal/ssh/config.go:174-201`、`internal/ssh/launcher.go:120-125`、`internal/ssh/launcher.go:179`、`internal/mcp/ssh.go:205-223`
- 配置解析了 `connect_timeout_seconds`、`auth_timeout_seconds` 和 ServerAlive 参数，但 `LaunchSpec` 没有这些字段，launcher 永远使用固定的 20/30/3 常量，`auth_timeout_seconds` 完全未使用。
- MCP 的 `timeoutMs` 只包住 `CreateManaged` 的启动调用。SSH 进程启动后立即返回 `connecting`，后续认证没有 deadline、取消清理或失败状态转换。
- 结论：连接可能长期停留在 `connecting`；超时字段对用户配置没有实际语义，属于生命周期缺口。

### A4 — 实际 managed SSH 启动继承了宿主机全部环境

- 位置：`internal/mcp/ssh.go:241-259`、`internal/terminal/process.go:23-34`、`internal/terminal/config.go:27-51`
- launcher 的 `CommandContext` 设置空环境，但 MCP 实际走的是 `session.CreateManaged` → `terminal.StartProcessSpec`；`ProcessSpec.Env` 为 nil 时，`childEnv(nil)` 复制 `os.Environ()`。
- 因此 SSH 进程会继承 `SSH_ASKPASS`、`DISPLAY`、`SSH_AUTH_SOCK`、`TERM` 等环境。当前 password 模式在 MCP 层被阻止，未发现密码已通过此路径泄露；但该环境边界不能支撑后续自动 password broker，也会让 Windows 运行行为依赖宿主环境。
- 结论：当前 key/agent/interactive 仍可启动，但受管 SSH 应使用明确的、经过审查的非秘密环境集合。

### A5 — managed SSH 断线后 Attach endpoint 不会自动清理

- 位置：`internal/session/manager.go:514-530`、`internal/mcp/ssh.go:282-300`、`internal/attach/server.go:165-177`
- managed SSH 进程退出时 Session 变为 `StateDisconnected`，仍保留在 Manager 和 `sshServer.entries` 中；这是为了保留最终屏幕，但没有同步关闭 Attach listener。
- Attach watcher 只在 Session 不再 known 时停止；`StateDisconnected` 仍是 known。现有输出订阅在 terminal 已结束后会收到 EOF，然后等待新的 lifecycle channel，listener 会继续存在，直到显式 `ssh_disconnect`、`terminal_destroy` 或服务关闭。
- 结论：显式销毁路径有清理，但 SSH 进程自然退出/网络断线后的 listener 资源不会立即回收，也没有回调将 SSH 索引和 Attach 状态同步更新。

### A6 — SSH MCP output schema 与规划中的结果契约不一致

- 位置：`internal/mcp/tools_ssh.json:5-27`、`internal/mcp/ssh.go:41-70`
- 当前返回字段使用 `attach`，规划契约使用 `attachCommand`；`ssh_hosts` 使用 `target`，没有规划中的 `targetKind`/可选 `hostname` 结构；`ssh_disconnect` 没有规划要求的 `destroyed` 字段，改为 `blocked`。
- 当前 handler 和 schema 内部相互一致，且 JSON 可解析，但客户端若按规划契约消费字段会发生兼容问题。

## 重点审查结论

### Password gate

当前是拒绝优先：password host 在 `ssh_connect` 入口失败，launcher 也拒绝 `AuthPassword`，不会创建 PTY 或暴露密码。Gate 本身只提供单一布尔回调，未绑定连接上下文，也没有实际 broker/Askpass 集成；因此安全边界可描述为“自动 password 未启用”，不能描述为“已实现 password gate”。

### 无配置时 13 工具兼容

通过。`ConfigureSSH(server, "")` 直接返回，`internal/mcp/tools.json` 未改动，工具名称顺序核对为原有 13 个；SSH 配置启用时追加四个工具。现有 race、vet 和 Linux 构建均通过。

### MCP schema

四个 SSH schema 文件格式正确，均使用 `additionalProperties:false`，输入字段边界和状态枚举已声明。发现 A6 的规划契约字段差异；此外代码只返回 `connecting`、`disconnected`、`failed` 或 `unknown`，没有受控认证证据来返回 `connected`，这一点当前诊断说明是诚实的。

### Session / Attach 清理

通过的部分：managed SSH 使用固定 executable + argv 的 PTY 入口；共享 Session Manager 容量门禁；`RestartNever`；managed Session 不进入普通 shell revival；hard reset 返回 `ErrNotRestartable`；Destroy、Sweep、Close 都调用幂等的 terminal + cleanup 清理。

未通过/有风险的部分：自然退出后的 managed Session 保留且 Attach listener 不立即回收（A5）；SSH MCP 的索引依靠后续 `ssh_list`/`ssh_connect` 调用惰性 reconcile，没有 Session lifecycle callback。`terminal_destroy` 后下一次 SSH 操作会清理索引，但不是即时同步。

### Windows 风险

Windows 无原生 runtime 证据。本次 Windows 命令只证明 `GOOS=windows CGO_ENABLED=0` 可交叉编译；没有验证 `ssh.exe` 的真实路径和 argv 行为、ConPTY 下的认证交互、Askpass 强制调用、路径含空格、Windows OpenSSH Server、host key 负例、取消/超时清理、Named Pipe ACL 或 credential/known_hosts ACL。`CheckPrivateFile` 在 Windows 明确返回不支持，因此不能把 Linux 权限测试外推到 Windows。

## 未覆盖项

- 授权 loopback `sshd` 的成功/错误密码、key、agent、interactive 登录。
- `SSH_ASKPASS_REQUIRE=force` 在有 PTY、无 DISPLAY、Linux 与 Windows OpenSSH 上的实际调用证据。
- 一次性 IPC/Askpass helper 的目标绑定、重复请求、过期、并发隔离和成功/失败/取消/服务关闭清理。
- 未知/变更 host key 在交付任何密码前被拒绝。
- 真实网络断线、SSH 进程退出、MCP 超时和客户端断线后的 Session/Attach 资源回收。
- Windows 原生 ACL、ConPTY、Named Pipe ACL、OpenSSH 版本差异和路径空格运行验证。

## 审查结论

本次五个提交的 Go 代码和交叉构建验证通过，原有 13 个工具的无配置注册路径保持不变。SSH 当前批次适合作为受控的 key/agent/interactive 实验性入口，但 A1、A2、A3、A4、A5 仍阻止宣称自动 password、完整生命周期清理或双平台安全验收。未修改源码，未执行远程登录，未 push，未切换分支。
