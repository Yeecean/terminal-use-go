# P1 Windows 终端核心实施者复验

- 类型：Audit；实施者自验，并非独立复审。
- 代码与测试基线：`3fc1bf0`；原 P1 指令 `c192299`。
- 环境：Windows 11 build 26200、amd64，Go 1.27.3、Node 24.16.0，本机 WSL Rocky Linux 9.8、Vim 和隔离回环 OpenSSH。
- 状态证据：[脱敏测试事件摘要](evidence/p1-windows-validation.json)；逐步骤提交与工作记录见下表。

P1 的 Windows 产品终端核心及 Session Manager 已实现，最终一次普通和 race 全量运行通过，代表性 WSL/Vim 与单层 SSH 用例均实际执行。验证期间另有一次 SSH 交互提示符超时：失败后服务端口和独立 SSH 认证均正常，原始终端画面为避免泄露密钥路径未记录；该次失败的原因未查明。**功能路径有通过证据，SSH 偶发失败的稳定性归因仍为 BLOCKED，不能把本报告写成完全无异常的 P1 独立验收。** P2 可继续不依赖该问题的工作，并应保留新增诊断、跟踪其复现。

| 规划验收项 | 状态 | 证据与范围 |
| --- | --- | --- |
| T02/T03/T05：Windows Shell、命令、环境、重置、Resize | PASS | `586034a`、`d72e03f`、`f8fbb52`、`0dab4e4`、`d93a208`、`13d2655`；[配置](../building/p1-shell-command-config.md)、[生命周期](../building/p1-terminal-lifecycle.md)、[会话管理](../building/p1-session-manager-core.md)。PowerShell/CMD、退出码 3、末批画面、软硬重置与同一子进程 Resize 有实机测试。 |
| T04/T06/T07 核心：CLI、TUI、WSL 与单层 SSH | PASS | `1a53d57`、`e22b38f`；[WSL/Vim](../building/p1-wsl-vim-integration.md)、[SSH](../building/p1-ssh-interactive-integration.md)。真实 Vim 进入和退出备用屏幕，WSL 与本机回环 SSH 均在退出后恢复 Windows 会话。仅覆盖本机授权服务。 |
| T07：SSH 偶发失败归因 | BLOCKED | 一次完整普通测试未观察到远端提示符；服务当时仍监听，随后直接认证成功。无当次画面，不能判断是测试、产品、Shell 还是环境。`3fc1bf0` 增加安全分类诊断；[排查记录](../building/p1-ssh-failure-diagnostics.md)。单独五次、Session 包三轮、并发组合五轮与十二轮以及最终普通/race 均通过，不能反推异常原因。 |
| T08–T11：应答、历史、快照、PNG、颜色、输入和等待 | PASS | `d72e03f`、`a464ecd`、`d98aba1`、`12c0ba9`、`48f4dd7`、`06e4f72`、`6168fea`、`1a71ade`、`dbd6bda`、`fd44b69`；[截图](../building/p1-screenshot-preview.md)、[主题逐色](../building/p1-theme-palette-verification.md)、[等待](../building/p1-wait-request.md)。P1 的 XTVERSION 正反例实际经过子进程、VT 回写和子进程接收；历史、中文、快照模式、完整 PNG 解码和键鼠按各记录验证。 |
| T13/T15：并发与资源回收 | PASS | `d93a208`、`44e0659`；[会话资源复验](../building/p1-session-resource-cleanup.md)。自然退出、硬重置、销毁、关停各三轮：该会话的进程句柄 `1→0`、五个管道端点 `5→0`，goroutine 恢复基线；额外持有进程句柄的负例被检出。 |
| P1 完整 MCP、远程网络、两级 SSH、Attach | BLOCKED / 后续阶段 | P1 只提供内部接口。P2 完成 13 个 MCP 工具、CLI、Named Pipe Attach 和完整协议对照；P3 完成认证 HTTP。独立物理主机、真实网络和两级 SSH 属后续整体验收，不能由本机回环推断。 |

## 最终执行与失败记录

在 `3fc1bf0` 上，`go version`、`go list -m all`、`go mod verify`、`go mod tidy -diff`、`go vet ./...` 通过。`CGO_ENABLED=0 go test -json -count=1 -timeout=180s ./...` 和 `go build ./...` 通过；`CGO_ENABLED=1 go test -race -json -count=1 -timeout=180s ./...` 通过，无 race 报告。两个包每次分别有 21、76 个 PASS 事件（均含子测试）；仅 `TestCloseReportsLiveAccessDenied` 正常跳过，因为它要求注入真实拒绝访问的 overlay。该用例单独以注入正例通过，去除错误传播的负例退出 1。

修复前一次全量 race 中，pattern 等待将重绘后的独立行误合并而失败。已将原始 ConPTY 数据与上游 xterm 回放对照、定位并修复依赖的显式换行标志；真实软换行仍保留，临时恢复原依赖时回归失败。修复见 `d0950ad`、[换行记录](../building/p1-vt-hard-linefeed-wrap.md)。另一次较早的 SSH 失败是隔离服务已退出；重启服务并校验主机密钥后通过，它与上表未归因的失败分开记录。

按指令重跑隔离模块 `tests/p0probe/`：模块测试通过，普通探针 17 项 PASS、0 BLOCKED，MCP 冒烟 11 项 PASS。该探针仍使用自己锁定的原版 VT 模块，不能代替产品根模块对本地 VT 补丁的测试。P0 六轮资源计量中本次子进程 `1→0`、管道 `4→0`，总句柄为 `[152 153 153 153 153 153 153]`、goroutine 均为 1。

## P2 交接与已知限制

- 修改同一会话必须经 `Session.Use` 串行化；`View` 用于读取或等待，返回的实例可能并发被重置或销毁。输入及其 `Perform` 稳定等待应放在同一个 `Use` 调用中。
- Windows Shell 的 `command` 等待是至少两秒静默的降级；真实五秒慢命令证明返回时命令仍可能运行。内部 WSL/SSH 命令应用 pattern 或 quiet 观察。
- 正则依赖 `regexp2`，已修复已测非 Unicode emoji 码元差异，但并非 JavaScript RegExp 全量兼容；单次回溯匹配约 100ms 超时。截图最多 200000 单元格，快照最多 1000000 单元格；超限返回错误，属于需在 P2 反映的兼容限制。
- VT 回复与用户输入共用有界队列；回复队列满会关闭会话。需后续高负载验证。已开始的阻塞写入不能靠一次 Context 取消回滚。会话满额替换时新旧进程可短暂同时存在。
- 本地 VT 模块保留了 v0.3.3 完整源码、测试、LICENSE 与 NOTICE，根模块通过 replace 使用；`go mod verify` 不校验本地目录。待上游修复后验证并移除替换。PNG 使用 Go Mono 和系统 CJK 回退，不能保证与上游字体逐像素一致。产品发布前按实际构建重新核对所有第三方许可及字体声明。
- SSH 夹具服务、临时密钥、已知主机文件和 PTY 诊断原始录制已清理。独立复审、远程物理主机、两级 SSH、P2 多客户端与慢客户端 Attach、Raw Mode 等尚未完成。
