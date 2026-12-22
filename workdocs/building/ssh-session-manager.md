# SSH Session Manager 接入

- 类型：Building
- 日期：2026-12-20
- 范围：`internal/session/manager.go`、`internal/session/managed_test.go`
- 依据：`RULE.md`、`workdocs/plans/ssh-module.md`、`workdocs/building/ssh-session-integration.md`
- 状态：P2 Session Manager 最小接入已完成；MCP、SSH launcher/config 和 `tools.json` 未改动

## 实现

新增 `Manager.CreateManaged` 和 `ManagedCreate`。默认路径直接接受
`terminal.ProcessSpec`，使用 `terminal.StartProcessSpec` 创建交互 PTY；需要一次性
启动资源的 launcher 也可以提供 `Start` 回调和幂等 cleanup。受管创建固定为
`KindManagedSSH` 与 `RestartNever`，并复用已有 create gate、容量、ID、observe、resize、
destroy、sweep 和 manager close 路径。

`ManagedIdentity` 只包含 alias、host 和认证类型等非秘密字段，没有密码、凭据、helper
capability 或私钥字段。身份信息不会进入 `terminal.Config` 或 tombstone 返回值。

受管进程创建后状态为 `connecting`，Session Manager 不推断认证成功，也不把进程存在、
屏幕输出或提示符当作 `connected`。进程退出后保留当前 terminal 和最终屏幕，状态改为
`disconnected`；输入返回 `ErrDisconnected`，`Prepare` 不会创建新进程。空闲回收或容量
回收后的受管 tombstone 返回 `ErrNotRestartable`，不会重放 SSH argv。

受管 session 在 `KeepAlive=true` 时与普通交互 shell 一样受保护；关闭保活后遵循原有
idle/LRU 回收策略。`Start` 返回的 cleanup 使用 `sync.Once`，在启动取消、manager close、
destroy、idle/容量回收和自然退出路径最多执行一次。

## 测试覆盖

`managed_test.go` 覆盖：

- 固定 executable + argv 创建、交互分类和 `connecting`/`disconnected` 生命周期；
- manager close 后 PTY 进程回收；
- 共享容量和 keep-alive 保护；
- idle 回收与禁止 revival；
- create gate 排队取消且不启动进程。

本批没有实现 SSH alias 索引、single-flight、认证状态确认、Attach 输入接线或 MCP 工具。
因此不会返回伪造的 `connected` 状态；这些能力由后续 SSH Manager 接入批次负责。

## 验证

已运行：

```sh
go test -race ./internal/session ./internal/terminal
```

结果：通过。

已运行：

```sh
go vet ./internal/session ./internal/terminal
```

结果：通过。另运行 `go vet ./...`，结果同样通过。

Windows 原生进程、真实 SSH 认证和跨平台 Askpass 验证不属于本批，不能由 Linux 测试替代。
