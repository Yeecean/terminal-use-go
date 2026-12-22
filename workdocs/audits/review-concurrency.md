# 并发与生命周期独立复审

- 类型：Audit
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 复审范围：`5e5a6a6..1fd6438` 七次 Linux 移植提交及当前共享分支，重点为 Session Manager、MCP 取消/关闭、并发重置/销毁、慢客户端和跨包锁顺序
- 复审计划：[Linux 移植七次提交独立复审](../plans/linux-review.md)
- 修复记录：[并发与生命周期复审修复](../building/review-concurrency.md)
- 修复提交：`5a1c73a`

## 结论

确认并修复一项服务关闭问题：stdio 服务存在长时间 `terminal_wait` 时收到 `SIGTERM`，会阻塞在 SDK 等待在途请求的关闭流程中。修复前由真实进程回归稳定复现，修复后同用例及全仓竞态测试通过。

在本次审查与并发回归覆盖的路径中，未发现 `internal/session` 仍有数据竞争或锁顺序死锁。Session Manager 的创建门控、会话操作串行化、重置替换和 Manager 关闭能正确协同；新增的 Linux 并发测试在 race detector 下通过。MCP 进度通知、Linux 慢 Attach 客户端等未完全实测的风险单列如下，未把它们虚报为通过。

## 七次提交逐项复审

| 提交 | 并发与生命周期相关改动 | 结论 |
|---|---|---|
| `6d87679` | 仅新增 Linux 适配计划，没有产品代码。 | 无并发影响 |
| `15d39a8` | 仅新增隔离基线审计。 | 无并发影响 |
| `76a1729` | 将 Attach 帧、Hub 和客户端循环提取为共享代码，新增 Linux UDS 监听。核对 `Hub`、`pipeServer`、订阅写入与会话观察路径。 | 共享 Hub 锁顺序未发现死锁；客户端阻塞输入问题已由共享分支的 `6b12b91` 修复，路径解析问题由 `137f37f` 修复，不在本次重复修改。 |
| `6ba0198` | 仅新增真实进程 E2E 脚本与审计；其 HTTP/信号用例没有尚在执行的长请求。 | 不覆盖本次发现的关闭挂起 |
| `c3f643a` | 提取通用 MCP 入口、平台辅助函数和 Attach 提示。当前 Linux 组合路径在 stdio 取消时先等 `MCP.Run`、后关会话，确认关闭挂起。 | 已修复于 `5a1c73a` |
| `77df7be` | 提取共享终端与 Session Manager；生产差异仅将默认 Shell 改为 `terminal.DefaultShell()`。本轮未改共享终端实现，独立核查并压力测试会话管理路径。 | 管理器未发现新竞态；跨包风险见下节 |
| `1fd6438` | 仅新增集成审计记录。 | 无并发影响 |

## 已确认问题与修复

### stdio 取消被在途等待挂起

原 `cmd/terminal-use/main.go` 在 `server.MCP.Run` 返回后才执行 `hub.Close()` 与 `manager.Close()`。SDK 的 `Connection.Close` 会等待在途工具处理器返回，而 stdio 请求上下文默认不受连接根上下文取消传播。一个默认最长 10 分钟的 `terminal_wait` 因此会让 `SIGTERM` 后的进程继续存活到该等待自然结束。

修复前：

```text
go test -race -count=1 -timeout=25s ./cmd/terminal-use -run '^TestLinuxStdioSIGTERMWithInflightWait$'
--- FAIL: TestLinuxStdioSIGTERMWithInflightWait (7.68s)
    main_linux_test.go:591: stdio server did not exit after SIGTERM with an in-flight wait
FAIL
```

`5a1c73a` 通过 `context.AfterFunc` 在取消上下文触发时先关闭 Session Manager 以结束终端等待，再关闭 Attach Hub。修复后：

```text
go test -race -count=1 -timeout=30s ./cmd/terminal-use -run '^(TestLinuxStdioSIGTERMWithInflightWait|TestLinuxStdioSIGTERMUnblocksTTYInput)$'
ok terminal-use-go/cmd/terminal-use 3.169s
```

## 锁顺序与并发语义核查

### Session Manager

- `Manager.mu` 只保护会话/墓碑映射、生命周期标志、配置、活动时间和清理状态。终端输入、等待、重置启动和关闭均不在持有该锁时执行长阻塞操作；`Create` 和墓碑复活使用 `createGate` 串行化进程启动，避免并发创建超过上限或为同一墓碑安装两个会话实例。
- 单会话修改操作由 `Session.Use` 的 `op` 令牌串行化；`HardReset` 持有该令牌启动新终端，再在 `Manager.mu` 下原子校验并替换 `s.term`。`Destroy` 和 `Close` 先在 `Manager.mu` 下移除会话并关闭 `retired`，再在锁外关闭终端；排队中的 `Use` 会得到 `ErrUnknown` 或 `ErrManagerClosed`。
- `HardReset`、`Destroy`、`Sweep` 在 `Manager.mu` 下先登记 `cleanup`，`Close` 先设置 `closed` 再等待清理；不存在关闭开始后新增清理计数。`WaitGroup.Add` 与 `Wait` 的顺序受管理器锁保护。
- `List` 在持有管理器锁时只调用终端的 `Size`、`PID` 和已完成终端的 `Wait`，不等待仍在运行的进程；终端方法内部锁顺序不会反向获取管理器锁。

新增 `TestLinuxManagerConcurrentPrepareRevivesOnce` 与 `TestLinuxManagerConcurrentCloseResetDestroyAndUse`，分别覆盖 8 个并发调用竞争同一墓碑复活，以及 8 轮 `HardReset`、`Destroy`、`Resize`、输入和 `Close` 交错。初始定向 race 运行通过（1.391s），最终全仓 race 再次通过。

### MCP 取消与服务关闭

- `register` 保持请求取消错误原样返回；普通请求超时或 HTTP 断线不会直接销毁后台终端，符合请求与会话解耦约定。
- HTTP 服务取消时使用 `srv.Close()` 而不是 `Shutdown`，不等待长期 SSE 连接自然排空；主进程的取消回调同时关闭 Session Manager，避免在途工具等待拖延终端回收。
- 修复后的 stdio 进程在存在长 `terminal_wait` 时能于 5 秒验收窗口内响应 `SIGTERM` 并正常退出。

### 跨包终端与 Attach

- `Terminal.Resize` 的锁序为 `ptyMu -> mu`；等待退出的 `closePTY` 在 I/O 与写入循环结束后执行，没有发现持有 `mu` 再获取 `ptyMu` 的反向路径。`Close` 的幂等关闭和输出排空由共享终端的 `sync.Once`/完成通道约束。
- `publishOutputLocked` 在终端 `mu` 内只把 PTY 字节复制到每个订阅者队列，不执行套接字写入。每订阅者上限为 1 MiB，超限记录 `ErrSlowSubscriber` 并移出订阅集合，因此慢 Attach 客户端不会持有终端锁阻塞 PTY 读取。
- Attach 服务端对每个连接串行化帧写入并设置 5 秒写入期限，`Hub` 限制 32 个并发连接。`stop` 关闭监听与客户端连接后等待 `serve`、输入读取和 watcher 协程，未见与 Session Manager 锁的反向等待。
- 当前共享分支已包含其他独立复审的 `6b12b91`（客户端阻塞输入退出）与 `137f37f`（路径解析校验）；本轮复核未对这两个范围重复提交修改。

## 验证结果

环境：Linux `amd64`，Go `1.27.3`，CGO 开启用于 race。

| 实际命令 | 退出码 | 结果 |
|---|---:|---|
| 修复前 `go test -race -count=1 -timeout=25s ./cmd/terminal-use -run '^TestLinuxStdioSIGTERMWithInflightWait$'` | 1 | FAIL，7.68s，服务未在 5 秒内退出 |
| 修复后 `go test -race -count=1 -timeout=30s ./cmd/terminal-use -run '^(TestLinuxStdioSIGTERMWithInflightWait\|TestLinuxStdioSIGTERMUnblocksTTYInput)$'` | 0 | PASS，3.169s |
| `go test -race -count=1 -timeout=90s ./internal/session -run 'TestLinuxManager(ConcurrentPrepareRevivesOnce\|ConcurrentCloseResetDestroyAndUse)$'` | 0 | PASS，1.391s |
| `gofmt -d cmd/terminal-use/main.go cmd/terminal-use/main_linux_test.go internal/session/linux_test.go` | 0 | 无输出 |
| `go test -race -count=1 -timeout=180s ./...` | 0 | 全部通过：`cmd/terminal-use` 7.279s、`internal/attach` 2.936s、`internal/mcp` 1.761s、`internal/session` 1.755s、`internal/terminal` 5.714s |
| `go vet ./...` | 0 | 无诊断输出 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/session ./internal/mcp ./cmd/terminal-use` | 0 | 无诊断输出 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-concurrency-review.exe ./cmd/terminal-use` | 0 | 生成 Windows 交叉构建产物 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-concurrency-review-session.test.exe ./internal/session` | 0 | Windows 测试二进制交叉编译通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-concurrency-review-cmd.test.exe ./cmd/terminal-use` | 0 | Windows 测试二进制交叉编译通过 |

## 未覆盖与风险

- **MCP 进度通知背压**：`terminal_wait` 的进度协程调用 `req.Session.NotifyProgress`，退出时等待该协程结束。若底层传输的 `Write` 忽略上下文且在慢客户端上阻塞，处理器返回可能被继续拖延。普通缓冲与本次信号回归未触发该条件，Linux 下也未构造连续 10 分钟通知填满管道或 TCP 窗口的测试；该项为未修复风险。
- **Linux 慢 Attach 客户端实测**：队列上限、写期限和锁外写入路径已做代码核查，但现有慢客户端运行测试位于 Windows 专属测试，本轮未在 Linux 用大输出和不读客户端复跑容量饱和场景。
- **HTTP 断线后的工具执行**：SDK 允许跨越客户端的请求流继续运行；业务层只保证断线/取消不自动终止终端。未做多个长时间 `terminal_batch` 在客户端断线后的资源占用压力测试。
- **Windows 真机**：Windows 目标只完成交叉 vet、构建与测试编译，未运行 Windows 原生 race、ConPTY 或 Named Pipe 实测，不能据此声明 Windows 真机通过。
- **共享工作树变化**：验证时分支已包含其他独立复审提交；`go test -race ./...` 证明当前合并树的测试结果，不等于单独对 `1fd6438` 的历史快照复跑。
