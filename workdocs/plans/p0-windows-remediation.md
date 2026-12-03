# Windows P0 整改开发指令

截至 `42b65b3`，上游 `v0.2.1` 已锁定为提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68`，13 个工具的 Schema 和行为样本已存入 `tests/testdata/upstream/v0.2.1/`。本轮先修复 A1、补齐 A2 实测，再验证 Go 探针从 Windows 进入 WSL 和授权 SSH 的链路，并核对 stdio、依赖和分发许可。本轮面向 Windows 宿主机，代码工作集中在 `tests/p0probe/`，实测使用 Windows 原生 ConPTY。 [P0 复审](../audits/p0-recent-work-review.md) · [Windows 范围决策](windows-only-scope.md) · [V1 开发指令](v1-development-instructions.md)

## 1. 修复 VT 数据竞争（A1）

1. 在 `tests/p0probe/main.go` 为 VT 状态建立同一同步边界。PTY 输出写入、尺寸变更、屏幕与历史读取、`shot.FromScreen` 以及 `snapshot.Capture` 遵守同一把锁。持锁期间完成单元格读取并采集独立的数据，释放锁后再渲染 PNG 或回放快照。
2. 使用当前 `vt.Emulator.TakeResponses` 非阻塞取得待发的终端应答，将应答与用户输入通过有序的写入路径送回同一 ConPTY。将阻塞 I/O、轮询等待与进程退出等待放在 VT 锁外。超时或启动失败时也要释放探针已创建的资源。
3. 在 Windows 上实际运行探针，包括输出更新与屏幕读取重叠的场景。运行 `go run -race .`，确认程序退出成功且竞态检测无报告。之前复审中的普通运行结果仅作对照。 [探针入口](../../tests/p0probe/main.go)

## 2. 补齐 Windows ConPTY 实测（A2）

优先在现有探针补断言，必要时增加一个小型测试子程序读取真实控制台状态。对错误、超时和断言失败返回非零退出码。每项记录可复现输入及观测结果。

| 检查 | 操作与通过条件 |
| --- | --- |
| Shell 与真实输出 | 分别用 PowerShell 和 CMD 通过 ConPTY 输入并执行命令，观察同一会话后续状态。匹配仅由执行产生的整行标记。例如 PowerShell 输入 `Write-Output ('p0-host-' + (6*7))`，等待 `p0-host-42`。 |
| Resize 与交互 | 把初始尺寸改为 `100×20`，由子程序查询控制台窗口并报告尺寸，核对 VT 同步更新。运行可交互的全屏程序，验证键盘输入、进入备用屏幕和退出后恢复主屏。 |
| 终端应答 | 让真实 ConPTY 子程序发出可转发到宿主 VT 的查询并读取回包。记录 PTY 输出里的查询、VT 生成的应答和子程序实际收到的对应值。若选定查询由 ConPTY 内部处理，先查证是否有可转发的查询。若当前依赖组合无法验证整条链路，记录限制与已验证的环节。 |
| 中文、软换行与 PNG | 用确定编码的输入产生中文宽字符、颜色、软换行和滚动历史，核对单元格宽度、换行标志及历史顺序。从同一状态生成可解码的 PNG，用 `shot.MissingGlyphs` 或同等检查确认选定字体覆盖测试字符。 |
| 快照回放 | 构造有历史、非默认光标位置和明确启用的终端模式的快照。用 `snapshot.Replay` 回放到同尺寸的干净 VT，核对可见单元格、光标、历史和选定模式。Windows Named Pipe 的单客户端帧协议对照现有上游样本。 |
| 退出与释放 | Command Session 先输出标记再按指定退出码结束，等待结束后校验最终输出和实际退出码。主动关闭仍运行的 Shell 后，确认测试子进程退出、读写 goroutine 返回、ConPTY 及探针持有的句柄释放。在同一探针进程重复启停以检查资源累积。 |

回放与帧协议的依据见现有样本。空闲回收沿用已核实的上游规则，待 P1 用受控测试条件覆盖。完整 Go Attach 的多客户端、慢客户端和 Raw Mode 在 P2 验收。同一阶段处理 A3，使 Attach 与会话上限脚本的失败断言退出非零，当前脚本继续用于采集。 [上游基准](../../tests/testdata/upstream/README.md) · [Attach 与会话上限记录](../building/p0.2-interactive-and-attach.md)

## 3. 验证 Windows 会话内的 WSL（A4）与 SSH

1. 从 Go 探针创建的 Windows Shell 交互进入 `wsl.exe`，在同一 ConPTY 执行无副作用的命令，匹配仅由 WSL 输出产生的标记，再以 `exit` 返回 Windows Shell。返回后执行另一条本地命令并断言其输出，证明原 Windows 会话可继续使用。
2. 在 Go 探针创建的 Windows 会话中，用系统 `ssh.exe` 连接已授权的测试主机。验证交互输入、远端输出及退出后本地会话继续可用。记录测试条件与去除凭据后的输出。T07 的两级嵌套场景纳入整体验收。
3. 记录这两条 Go 链路各自的结果，引用已有 Node.js WSL 记录作参考。缺少 WSL 发行版、SSH 测试主机或授权账号时，把对应场景标为 `BLOCKED` 并完成其他可执行的检查。 [上游 WSL 实测](../building/p0.2-interactive-and-attach.md)

## 4. 补齐 stdio、构建和许可验证

1. 在 `tests/p0probe/mcpsmoke/` 使用 Go SDK 的 `mcp.CommandTransport` 启动测试服务子进程，由服务用 `mcp.StdioTransport` 接入。经实际 stdin/stdout 完成初始化、`tools/list`、文本与可解码的 PNG ImageContent 调用，再确认子进程正常退出。使用本次探针生成的 PNG，并在缺少或无法解码时报告失败。 [现有 MCP 冒烟入口](../../tests/p0probe/mcpsmoke/main.go)
2. 在 `tests/p0probe/` 执行下列检查。记录 Windows 版本与架构、Go 版本、模块版本、命令与退出状态。如果 `go test` 报 `[no test files]`，只记录包编译结果。

```powershell
go version
go list -m all
go mod verify
go vet ./...
go test ./...
```

3. 在单独的 PowerShell 会话设置 `$env:CGO_ENABLED = '0'`，分别执行 `go build -o p0probe.exe .` 和 `go build -o mcpsmoke.exe ./mcpsmoke`，运行成功构建的 `p0probe.exe` 与 `mcpsmoke.exe`。竞态运行使用支持 `-race` 的单独环境。若无 CGO 构建失败，记录实际错误及可行替代方案。
4. 根据实际 Windows 构建核对直接依赖、传递依赖、上游复制内容及截图字体的许可证和版权声明。记录版本、来源、许可及随二进制分发的条件。需要 CJK 回退字体时，验证字形覆盖并明确使用系统字体还是随程序分发经许可的字体。确认后的依赖组合留在探针的 `go.mod` 和 `go.sum` 供 P1 复用。 [早期依赖验证记录](../building/p0-dependency-spike.md)

## 5. 记录证据并确认能否进入 P1

- 实施改动和复现命令写入 `workdocs/building/`。验收在 `workdocs/audits/` 逐项记录预期、实测结果和 `PASS`、`FAIL` 或 `BLOCKED`，注明对应提交和证据位置。每项独立工作验证完成后提交，Commit 正文附摘要和工作文档的仓库相对路径。 [RULE.md](../../RULE.md)
- 进入 P1 前，确认固定的 Windows 兼容基准可用，A1 竞态和 A2 断言已关闭，Go 探针的 WSL、授权 SSH 和真实 stdio 已实测通过，构建结论与依赖、字体许可已记录。关键项失败或因环境受阻时，记下具体原因，继续完成其他 P0 项，完整移植等待 P0 通过。 [工程规划书](../../terminal-use-go-v1-plan.md)
