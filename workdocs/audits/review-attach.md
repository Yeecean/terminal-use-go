# Attach 独立复审

- 类型：Audit
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 复审范围：`5e5a6a6..1fd6438` 中 `internal/attach` 的 Linux 移植及后续共享拆分
- 复审计划：[Linux 移植七次提交独立复审](../plans/linux-review.md)
- 修复记录：[Attach 独立复审修复](../building/review-attach.md)
- 关联提交：`6b12b91`、`137f37f`

## 范围与方法

逐项对照 `5e5a6a6` 的 Windows Named Pipe 实现、`76a1729` 的公共/Linux 拆分和相关测试，核查：

- 私有运行目录的所有者、`0700` 模式、符号链接与实际路径解析。
- Unix Domain Socket 的 `0600` 模式、独占绑定、陈旧端点 inode 校验和关闭清理。
- 服务端 `Accept` 与客户端建连后的 `SO_PEERCRED` UID 校验。
- 客户端交互循环、Ctrl+] 脱离、服务端脱离、异常断连、上下文取消和协程回收。
- 真实 PTY 下的 raw mode 进入/恢复、初始 resize 与 `SIGWINCH`。
- 服务端 Hub、多客户端、hard reset 重连、会话销毁、停止等待与慢连接边界。
- Windows 命名管道 ACL、控制台恢复顺序和 resize 轮询是否被共享重构改变。

## 发现与处理

### 客户端输入 goroutine 回收

原实现直接在 goroutine 中调用 `os.Stdin.Read`。服务端发送 `Detach`、连接断开或上下文取消后，`RunClient` 可以返回，但输入读取 goroutine 仍阻塞在标准输入上。

已在 `6b12b91` 修复：Linux 输入改为带上下文检查的 `poll` 读取，`RunClient` 返回前取消上下文、关闭连接并等待输入与连接监视 goroutine 退出。新增 `TestRunClientReleasesInputAfterServerDetach` 与 `TestRunClientContextCancelBoundsBlockedInput`，后者要求阻塞输入下在 1 秒内返回 `context.Canceled`。Windows 仅增加委托到原 `os.File.Read` 的平台适配，退出等待保持原有无阻塞行为。

### 路径解析绕过实际目录校验

原实现用 `filepath.Dir` 先做字面清理，再校验目录权限。形如 `link/../attach.sock` 的路径会在字面清理后指向私有目录，内核实际解析却先跟随符号链接再执行 `..`，可落入 `0755` 目录。

修复前 `TestLocalSocketRejectsTraversalToInsecureDirectory` 实际失败：`ListenLocal` 在 `0755` 实际目录创建了 socket，`validateLocalSocket` 也接受了该路径。

已在 `137f37f` 修复：按原始路径拆出末级名称，以 `Lstat` 按内核语义验证实际目录并拒绝末级符号链接，再用 `filepath.EvalSymlinks` 得到规范化目录并二次校验。服务端绑定、陈旧 socket 清理、客户端拨号和 `FindPipes` 均使用规范化路径，避免校验后再次经符号链接解析。

## 复核结果

| 检查项 | 结论 | 证据 |
|---|---|---|
| 私有目录与 UDS 模式 | PASS | `TestListenLocalPermissionsPeerAndCleanup` 验证目录 `0700`、socket `0600`、当前 UID 所有权，以及关闭删除 |
| 占用、普通文件与不安全目录保护 | PASS | `TestListenLocalRefusesActiveAndForeignPaths` 与路径遍历回归 |
| 陈旧 socket 清理 | PASS | `TestListenLocalCleansOwnedStaleSocket`、`TestFindPipesFiltersIdAndCleansStale`，清理按 dev/inode/UID 核对 |
| 对端 UID 策略 | PASS（本机 UID） | 当前用户通过实际 `SO_PEERCRED` 接受路径；`TestPeerUIDPolicy` 覆盖不同 UID 比较失败 |
| 异常断连与客户端协程 | PASS | 服务端 `Detach`、上下文取消回归及 `go test -race` |
| 服务端协程与资源回收 | PASS（受测路径） | `TestUnixSocketReplayInteractionResetAndCleanup`、Hub `stop/wg.Wait` 代码核查及 race |
| raw mode 恢复与尺寸 | PASS | `TestRunClientCtrlDetachAndRawModeRestore` 使用真实 PTY，覆盖初始尺寸、`SIGWINCH`、Ctrl+] 和 termios 恢复 |
| Windows 保持 | PASS（仅交叉编译） | Windows 文件未改路径安全逻辑，新增输入适配直接调用原实现 |

## 实际验证命令

环境：Linux `amd64`，Go `1.27.3`，当前 UID `1000`。

| 命令 | 真实结果 |
|---|---|
| 修复前：`go test -count=1 -timeout=20s -run '^TestLocalSocketRejectsTraversalToInsecureDirectory$' -v ./internal/attach` | FAIL，`listen` 与 `dial` 均复现 |
| `go test -race -count=1 -timeout=30s -run '^TestLocalSocketRejectsTraversalToInsecureDirectory$' -v ./internal/attach` | PASS |
| `go test -race -count=1 -timeout=20s -run '^TestRunClient(ReleasesInputAfterServerDetach|ContextCancelBoundsBlockedInput)$' -v ./internal/attach` | PASS |
| `go test -race -count=1 ./internal/attach` | PASS |
| `go vet ./internal/attach` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/attach` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c ./internal/attach -o /tmp/terminal-use-attach-review-windows.test.exe` | PASS |
| `gofmt -d internal/attach/client.go internal/attach/client_linux.go internal/attach/client_windows.go internal/attach/client_linux_test.go internal/attach/listener_linux.go internal/attach/listener_linux_test.go` | 无输出 |

## 未覆盖与风险

- **慢 Attach 客户端**：代码层面有每订阅者 1 MiB 队列上限、5 秒写期限和最多 32 连接的上限。现有慢客户端运行测试位于 `server_windows_test.go`，本次未在 Linux 运行独立慢连接压力测试，也未重跑 Windows 真机用例。
- **跨 UID**：未创建第二个物理 Linux 账号验证真实拒绝连接。仅验证当前 UID 接受路径、UID 比较失败分支和 `SO_PEERCRED` 代码路径。
- **信号与 raw 恢复**：真实 PTY 测试覆盖 Ctrl+] 正常脱离后的恢复；上下文取消回归不经过 TTY raw mode，未单独覆盖 `SIGTERM` 进入 raw mode 后的恢复。
- **文件系统并发**：路径解析与权限在操作前已按规范路径校验，但没有内核目录文件描述符或 `openat` 隔离。相同 UID 在检查和绑定之间恶意替换路径不在本次实测范围。
- **Windows 真机**：只完成 Windows `amd64` 交叉 vet 和测试编译，不能据此宣称 Windows 运行行为已在本机复验。
