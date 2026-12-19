# 共享交互终端保活（Building A）

- 类型：Building；依据：`workdocs/plans/shared-keepalive.md`。

`session.Options` 新增 `KeepAlive bool`，零值仍为 `false`，保持原有空闲回收与 LRU 淘汰策略。启用后只保护不带 `Command` 的交互会话，命令一次性任务继续按空闲与容量策略回收。

`Manager.Sweep` 在保活模式下跳过交互会话，仍清理空闲的命令会话并保留墓碑过期规则。创建和复活路径按最近活动时间选择可回收项，跳过受保护的交互会话。容量已满且所有会话均受保护时返回带 `ErrCapacity` 的明确错误。`Create` 和 `Prepare` 都在启动新进程前完成容量预检，因此满额失败不会让待执行命令产生副作用。复活失败发生在删除墓碑和安装新会话之前，原墓碑保持不变。显式 `Destroy` 与 `Close` 不受保活影响。

CLI 新增 `--keep-alive`，默认值为 `true` 并传给 `session.Options.KeepAlive`；传入 `--keep-alive=false` 恢复原策略。

测试使用模拟时钟和小容量管理器，覆盖：

- KeepAlive 下 Sweep 保留交互会话，同时回收空闲命令会话。
- 容量压力下优先淘汰命令会话，即使交互会话更旧；全部受保护时明确报错，不删除原会话、不新增墓碑，且被阻止的命令未创建副作用文件。
- 满额复活失败保留原墓碑、活动会话和进程；出现可回收命令后，复活淘汰该命令并恢复交互会话。
- `Options` 零值保持原有 LRU 淘汰和 idle-kill 行为。
- 显式销毁和关闭均能终止受保护会话。
- CLI 帮助显示 `--keep-alive` 默认启用，`--keep-alive=false` 可正常解析。

已执行验证：

- `go test ./internal/session -run 'TestKeepAlive' -count=1 -v`：通过。
- `go test ./internal/session -run 'TestKeepAlive' -count=5`：通过。
- `go test ./internal/session ./cmd/terminal-use -count=1`：通过。
- `go test -race ./internal/session -count=1`：通过。
- `go vet ./internal/session ./cmd/terminal-use`：通过。
- `GOOS=windows CGO_ENABLED=0 go test -c` 分别编译 `internal/session` 与 `cmd/terminal-use` 测试二进制：通过。

未执行 Windows 真机运行测试；Windows 侧运行验收由 Audit 范围负责。
