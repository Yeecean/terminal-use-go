# Windows P0 探针验收整改

- 类型 Building
- 基线 `757b888`
- 环境 Windows 11 build 26200、amd64、Go `go1.27.3`

本轮修复最后一次独立复审发现的五项问题，使用现有 P0 探针和锁定的依赖。SSH 正例使用本机 WSL Rocky Linux 9.8 中的独立回环 sshd。临时服务、客户端密钥及主机配置已清理。 [复审报告](../audits/p0-remaining-work-report-review.md)

| 整改 | 实现与实测 |
| --- | --- |
| 会话回收 | `checkRelease` 在预热与六轮计量中查询当前进程的句柄表，按子进程 PID 与 ConPTY 的四个管道端点核对。关闭后等待子进程回收和输出泵结束，再检查该子进程和管道句柄均为零。单测实测持有额外的进程句柄，检测到关闭后仍有一个，主动释放后计数归零。在竞态版第 1 轮保留一个句柄直至验收结束时，`release-on-close` 失败，退出 `1`。 |
| VT 应答 | 已透传的查询必须收到预期类型和内容的应答，生成、写入、接收三个阶段分别与预期核对。XTVERSION 的帧包含 `DCS > \|`、锁定 VT 的版本文本及结束序列。替换成 DA3 帧时，即使三个阶段的字节相同，竞态版仍失败。普通版没有生成应答或丢弃实际写回时也失败，三项均退出 `1`。 |
| SSH 空格路径 | 用 Windows 参数转义构造一条原生命令行，由 PowerShell `Start-Process -NoNewWindow -Wait` 在原会话中启动系统 OpenSSH。配置值保留路径内部的引号和严格主机密钥校验。有效 `known_hosts` 置于含空格的目录，完成交互输入、退出和原 Windows 会话恢复。换成含空格路径中的空文件时，只有 SSH 项失败，退出 `1`，该文件仍为零字节。 |
| CMD 长路径 | CMD 用启动参数设置 `P0-CMD>`，就绪后提交两行命令并等待计算结果整行 `out-42`。56 字符及 139 字符的运行目录均通过。 |
| 截图颜色 | 在生成 PNG 的同一网格上，逐格验证整行 `COLOR-42` 的前景色为 xterm 亮红。将 PowerShell 输出改为蓝色时，颜色与截图断言失败，退出 `1`。 |

完整正例从三个新运行目录启动。同一台 Windows 宿主上的普通版两次和竞态版一次均为 17 项 `PASS`、0 项 `BLOCKED`、退出 `0`。每轮的子进程句柄为 `1→0`、管道句柄为 `4→0`。三次总句柄序列依次为 `[151 152 152 152 152 152 152]`、`[157 158 158 158 158 158 158]`、`[158 159 159 159 159 159 159]`，goroutine 始终为 1。总量供诊断使用，各轮同时检查本次会话的实际资源。旧报告中的 `148→151` 波动仍无归因。 [回收与界面检查](../../tests/p0probe/main.go) · [Windows 句柄检查](../../tests/p0probe/host_windows.go) · [应答检查](../../tests/p0probe/query.go)

## 复现

在 `tests/p0probe/` 运行下列 PowerShell 命令。普通探针从新目录运行，随后在同一目录运行 `mcpsmoke.exe`。竞态探针从另一个新目录运行。受控 SSH 环境使用 `P0_SSH_HOST`、`P0_SSH_USER`、`P0_SSH_PORT`、`P0_SSH_KEY` 和 `P0_SSH_KNOWN_HOSTS` 指定，主机密钥文件在测试前固定。检查每项状态与退出码。

```powershell
go mod verify
go list -m all
go vet ./...
go test -count=1 ./...
$env:CGO_ENABLED = '0'
$run = Join-Path ([IO.Path]::GetTempPath()) ('p0-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $run | Out-Null
go build -o "$run/p0probe.exe" .
go build -o "$run/mcpsmoke.exe" ./mcpsmoke
go version -m "$run/p0probe.exe" "$run/mcpsmoke.exe"
Push-Location $run
.\p0probe.exe
.\mcpsmoke.exe
Pop-Location
$env:CGO_ENABLED = '1'
go test -race -count=1 ./...
go build -race -o "$run/p0probe-race.exe" .
New-Item -ItemType Directory "$run/race" | Out-Null
Push-Location "$run/race"
..\p0probe-race.exe
Pop-Location
```

行为负例使用 `go build -overlay`，临时替换被测函数的输入或写回行为。分别保留第一个计量轮的子进程句柄，替换 XTVERSION 回复、跳过写入或跳过生成，以及把 `-ForegroundColor Red` 改为 `Blue`。SSH 负例只替换已知主机文件。stdio 负例分别在无图片和含半截图片的独立目录运行冒烟程序。 [句柄单测](../../tests/p0probe/host_windows_test.go) · [VT 单测](../../tests/p0probe/query_test.go) · [颜色单测](../../tests/p0probe/screen_test.go)
