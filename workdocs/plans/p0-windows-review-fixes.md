# Windows P0 复审整改指令

基于 `71d7daf` 的七项复审发现，先修复进程回收，再验证 Resize、终端应答和 VT 状态，然后补齐 WSL、SSH、stdio 与许可证据。实现在 `tests/p0probe/` 内完成，使用 Windows 原生 ConPTY。沿用已锁定的上游基准和候选依赖，涉及替换时按 P0 原有流程记录理由并复验。A1 的同步修复随本轮回归验证，A3 的 Attach 和 51 会话采集仍在 P2 验收。 [整改验收复审](../audits/p0-windows-remediation-review.md) · [原 P0 指令](p0-windows-remediation.md) · [Windows 范围](windows-only-scope.md)

用全新的测试会话跑正例。负例在测试夹具或临时构建中改变一个条件，再执行同一条断言路径。记录预期和实际失败项，确认故意破坏的用例产生 `FAIL`，探针退出非零。缺少环境或依赖能力时记录 `BLOCKED` 及原因，继续其他可独立执行的工作。

## 1. 进程退出、输出排空与句柄回收（A2.6，复审第 3 项）

1. 修改 `term.start`、`Close` 和 `shutDown`。成功启动后，每个进程只调用一次 `xpty.WaitProcess`，通过完成通知同步发布进程状态、退出码和错误，供命令退出检查及清理路径共用。等待、关闭和写回均在 VT 锁外完成。保留首次 `Close` 的错误，重复关闭返回同一结果。启动失败时只清理已创建的资源，根据实际启动状态决定是否等待读循环。
2. `checkCommandExit` 使用会产生末行标记并以 `3` 退出的命令。进程退出后继续读到预期末行，随后关闭 ConPTY、等待读循环返回，再读取冻结的 VT 画面。通过条件同时包含实际退出码 `3` 和关闭后仍可读的末行。预期的 `*exec.ExitError` 使用退出码判定。等待超时或非预期的读取错误均判失败。
3. `checkRelease` 从仍在运行的 Shell 开始。关闭时保持输出泵可读，记录 ConPTY 关闭结果、进程等待结果和读循环返回。等待超时判为失败，同时完成该探针子进程的终止及回收，并记录超时和最终状态。清除当前固定返回的 `childExited=true` 与调用方丢弃退出结果的做法。
4. 在同一探针进程预热后，重复启停，逐轮记录句柄数和 goroutine 数。核对每次等待与关闭实际持有的资源，使用稳定区间判断是否累积。读取句柄数失败时记录 Win32 错误，标明计数证据不可用。先用最小 `Start → Wait → Close` 试验定位此前的增长。当前 `conpty v0.2.0` 的 `Spawn` 把 `CreateProcess` 的进程句柄交给调用方，`xpty v0.1.4` 的 `ConPty.start` 又调用 `os.FindProcess`，原始句柄未在调用路径中关闭。若需薄适配，从 `start_windows.go` 复用 `Spawn`，保持原目录、环境与启动参数，取得 Go 进程对象后用 `CloseHandle` 释放原始句柄。查找失败时通过原始句柄终止本次启动的进程，等待退出后释放句柄。选择已修复的兼容版本也需重跑该试验。

正例应得到退出码、最终画面、清理状态和逐轮计数。负例用测试夹具返回进程等待超时或清理错误，确认 `release-on-close` 失败。 [生命周期](../../tests/p0probe/term.go) · [退出与回收检查](../../tests/p0probe/main.go#L571) · [Windows 启动入口](../../tests/p0probe/start_windows.go)

## 2. 证明 Resize 真实改变两侧尺寸（A2.2，复审第 2 项）

1. 在 `checkResize` 专用会话中使用 `80×24` 起步。先从同一个 ConPTY 子进程查询 `[Console]::WindowWidth` 和 `WindowHeight`，同时读取 VT 尺寸，两边必须都是 `80×24`。
2. 执行 `Resize(100, 20)`。再次让同一子进程查询并报告，同时读取 VT 尺寸。为两次查询使用不同阶段标记，等待完整的输出行，例如 `size-before=80x24` 和 `size-after=100x20`，标记中的数值由子程序计算。记录两侧前后尺寸。备用屏幕及按键仍由现有独立用例验证。
3. 分别跳过 ConPTY 的 Resize 调用和 VT 的 Resize 调用。前者须因子进程仍报告旧尺寸而失败，后者须因 VT 尺寸仍旧而失败。恢复正常代码后重跑正例。 [Resize 入口](../../tests/p0probe/main.go#L218) · [实际 Resize](../../tests/p0probe/term.go#L92)

## 3. 确认终端应答确由宿主 VT 写回（A2.3，复审第 1 项）

1. 先给 `checkTerminalAnswer` 加临时诊断。每个子进程只发一次候选查询，记录发出的字节、`pty.Read` 收到的原始输出、`emu.TakeResponses` 产生的应答、PTY 写回的字节数与错误，以及同一个子进程读到的完整应答。控制序列可能跨读块，子进程应等待完整帧并设置超时。读超时后结束该测试子进程，避免残留读取抢走后续应答。Windows 控制台模式切换失败要直接报告。
2. 用诊断区分 ConPTY 自行应答和宿主 VT 回写。先查当前 CPR、DA1 在宿主输出中是否可见，再选实际观察到透传的应用查询做端到端用例。通过要求是同一查询到达 VT，VT 生成的完整应答成功写回，子进程收到的应答与写回一致。仅核对 `ESC[` 开头与 `R` 结尾的判断应移除。
3. 对已经观察到透传的查询，在临时构建中保留处理、仅丢弃 VT 应答。子进程即使收到 Windows 自行生成的回复，端到端断言也必须因为缺少 VT 写回证据而失败。若当前依赖和宿主上没有找到可透传查询，分别记录 Windows 应答实测和本地 VT 应答实测，将完整链路标为 `BLOCKED`，附 Windows build、依赖版本、尝试的查询及字节证据。 [查询子进程](../../tests/p0probe/main.go#L317) · [Windows 读取](../../tests/p0probe/host_windows.go) · [VT 回写](../../tests/p0probe/term.go#L71)

## 4. 校验历史内容、快照模式和中文 PNG（A2.4、A2.5，复审第 5 项）

1. 在 `checkScreenContent` 中输出一段已知编号标记，再输出足量填充行，让用于断言的整段标记都离开可见屏幕。按滚动历史的实际顺序取这些标记，与预期列表逐项比较。缺失、逆序或重复均失败。负例保留 `SB-01`，交换两条历史记录，确认断言失败。
2. 修复 `checkSnapshot`。等待明确的最后一条输出，并检查等待结果。构造包含已知历史、非默认光标、可区分的单元格和明确启用的模式的源状态，例如 bracketed paste（DEC 2004）。在同一次加锁采集得到源快照，使用 `snapshot.Replay` 回放到同尺寸的干净 VT，然后再次采集。比较可见单元格的内容、宽度、选定样式、光标位置、历史实际内容与顺序，以及选定模式的真实值。明确断言该模式在源端已开启，覆盖 `snapshot.State.Modes` 中实际选定的模式。
3. 做两次独立的快照负例。第一次改动一个历史字符并保留原行数，第二次去掉源端开启的模式。两次都以未改动的源快照为期望，快照断言均应失败。
4. 在中文宽字符及颜色仍可见时，通过 `shot.FromScreen` 取得独立网格，并确认网格包含目标字符和颜色。给 `shot.MissingGlyphs` 和 `shot.RenderPNG` 传入同一网格和带同一回退字体的 `shot.Frame`。核对缺字返回值和错误、PNG 完整解码结果及文件写入结果。移除回退字体后，已知缺字的样本应使字形检查失败。生成的截图供本轮 stdio 使用。缺少所需字体时记录具体资产，系统字体在运行时从 Windows 读取。 [屏幕与 PNG 检查](../../tests/p0probe/main.go#L397) · [快照检查](../../tests/p0probe/main.go#L530)

## 5. 实测 WSL 和授权 SSH 的交互往返（A4，复审第 4 项）

1. 修改 `checkWSL`，先从探针创建的 Windows PowerShell 启动交互式 WSL Shell，等待本次进入后的内层提示符。再单独发送无副作用的命令，例如运行 `uname -s` 并用 Bash 算术生成 `p0-wsl-42`。等待只能由内层执行产生的整行标记，并记录 Linux 输出。随后单独发送 `exit`，等待新的外层提示符。最后执行另一条本地命令，确认同一 Windows 会话可以继续工作。
2. 修改 `checkSSH`，复用 `P0_SSH_HOST`、`P0_SSH_USER`、`P0_SSH_KEY` 连接已授权测试主机，使用系统 `ssh.exe` 请求交互式终端并沿用主机密钥校验。按「连接并等待内层提示符 → 单独发送命令 → 收到远端标记 → 发送 `exit` → 收到本地新标记」验证。记录去除凭据和个人路径的输入步骤及输出。缺少授权主机、凭据或 WSL 发行版时将对应场景标为 `BLOCKED`。
3. 把就绪、内层输出、外层恢复作为不同断言。命令行回显、上一轮提示符、启动参数里的单次远程输出都不能满足这组断言。可在本地夹具中省略内层输入或显式退出，验证缺步骤时该用例失败。两级嵌套 SSH 仍按 T07 在整体验收覆盖。 [WSL 用例](../../tests/p0probe/main.go#L649) · [SSH 用例](../../tests/p0probe/main.go#L680)

## 6. 对 stdio 收到的 PNG 完整解码（复审第 6 项）

1. 把 `p0Dir()` 的测试目录和两个探针的截图路径指向本次运行目录。备用屏幕脚本与 `p0-screenshot.png` 均放入新建的临时目录，stdio 探针及其子进程从同一位置读取 PNG。核对截图实际写入成功。
2. 在 `mcpsmoke` 客户端对收到的 `ImageContent.Data` 调用 `png.Decode`，同时核对 `image/png` 和解码后的尺寸。服务端缺图须返回明确错误。保留真正的子进程传输、初始化、`tools/list`、文本响应及子进程退出状态检查。工具返回错误或完整解码失败时使冒烟进程退出非零。
3. 分别用本轮完整 PNG、缺失 PNG、保留头部但截断像素数据的 PNG 运行。完整文件应通过，另外两次均应在实际 stdio 链路上失败。截断对照使用单独目录，记录原始和截断后的字节数、完整解码错误和进程退出码。 [stdio 冒烟入口](../../tests/p0probe/mcpsmoke/main.go)

## 7. 从两份构建清单补齐许可证（复审第 7 项）

1. 对重新构建的 `p0probe.exe` 和 `mcpsmoke.exe` 分别运行 `go version -m`。按模块路径和版本合并，注明每个依赖进入哪份二进制。上一轮记录的 22 个终端模块、9 个 MCP 模块和 7 个 MCP 独有模块用于对照，以本轮产物为准。
2. 核查上轮遗漏的 `github.com/modelcontextprotocol/go-sdk`、`github.com/google/jsonschema-go`、`github.com/segmentio/asm`、`github.com/segmentio/encoding`、`github.com/yosida95/uritemplate/v3`、`golang.org/x/oauth2`、`golang.org/x/time`。从锁定版本的许可文件、版权及适用的 `NOTICE` 记录分发义务。Go SDK v1.9.0 按其 `LICENSE` 记录 MIT 与 Apache-2.0 的适用情况。核对复制的上游内容、嵌入字体和运行时读取的系统字体，记录各自的来源及许可条件。
3. 将两份构建清单与许可表逐项对照，每个实际链接的模块均有版本及许可来源。字体和上游复制材料随对应的分发说明记录。 [上一轮许可记录](../building/p0-stdio-build-license.md) · [Go SDK v1.9.0 LICENSE](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.0/LICENSE)

## Windows 复验与 P1 交接

在 `tests/p0probe/` 记录 Windows build、架构和依赖版本。执行 `go version`、`go list -m all`、`go mod verify`、`go vet ./...`、`go test ./...`。如果仍显示 `[no test files]`，将该结果记为编译检查。

在 Windows PowerShell 中从仓库根目录执行普通构建。逐条确认命令成功后再运行它生成的产物，并记录每次退出码与 `PASS`、`FAIL`、`BLOCKED` 清单。

```powershell
Set-Location tests/p0probe
$env:CGO_ENABLED = '0'
$p0Run = Join-Path ([IO.Path]::GetTempPath()) ('ownterminal-p0-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $p0Run | Out-Null
go build -o "$p0Run/p0probe.exe" .
go build -o "$p0Run/mcpsmoke.exe" ./mcpsmoke
go version -m "$p0Run/p0probe.exe" "$p0Run/mcpsmoke.exe"
Push-Location $p0Run
.\p0probe.exe
.\mcpsmoke.exe
Pop-Location
```

另用支持竞态检测的 Windows 工具链，在单独临时目录以 `CGO_ENABLED=1` 执行 `go build -race -o <临时目录>/p0probe-race.exe .` 并实际运行生成的探针。确认无竞态报告，覆盖终端读写、Resize、快照、关闭的修正路径。负例及普通运行分别留存结果。

实施与复现命令记录在 `workdocs/building/`，复验在 `workdocs/audits/` 逐项记录环境、命令、预期、实际结果及证据位置。独立工作验证后提交，Commit 正文附摘要与工作文档相对路径。按现行 P0 条件判断能否进入 P1，尤其确认真实 VT 回写、交互式 WSL 与授权 SSH 的状态。关键项仍为 `FAIL` 或 `BLOCKED` 时，记录缺口并继续其余工作，P1 等待 P0 通过。 [工作规范](../../RULE.md) · [P0 交接条件](p0-windows-remediation.md)
