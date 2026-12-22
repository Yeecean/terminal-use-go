# Windows 回归独立复审

- 类型：Audit
- 日期：2026-12-19
- 审查范围：`5e5a6a6..1fd6438` 七次 Linux 移植提交与基线 `5e5a6a6`
- 修复提交：`bb73b03`；[修复记录](../building/review-windows.md)
- 环境：Linux amd64，Go 1.27.3（`go version go1.27.3 linux/amd64`）

## 结论

Windows 默认 Shell、PowerShell/CMD 参数、环境过滤、ConPTY 启动、Named Pipe ACL、控制台模式恢复、MCP 提示文字和打包入口在七次提交后保持基线行为。发现并修复一项 Windows 关闭回归：`77df7be` 提取共享 `Terminal` 后，`stopProcess` 在 `Kill` 返回未消解错误时提前返回，跳过 `closePTY`；若把关闭移到错误返回前，先唤醒的 `waitLoop` 又可能遗漏终止错误。`bb73b03` 在 Windows 文件内恢复“先记录终止错误、再无条件关闭 ConPTY”，并向共享 `Close` 返回 `nil` 以避免重复记录。未发现需要修改共享代码的未决 Windows 问题。

共享 `internal/terminal/terminal.go` 将异常输出读取诊断从 `read ConPTY` 泛化为 `read PTY`，只影响内部错误文字，未按功能回归处理。Windows 专属修改未触及 `client_windows.go`、共享代码、工具契约、历史记录、`tools.json`、`tests/p0probe` 或打包脚本。

## 七次提交逐项比对

| 提交 | Windows 影响与证据 | 结论 |
| --- | --- | --- |
| `6d87679` | 仅新增 Linux 计划文档。 | 无回归 |
| `15d39a8` | 仅新增 Linux 基线审计。 | 无回归 |
| `76a1729` | `frame_windows.go`、`frame_windows_test.go` 改名为共享文件，内容 SHA-256 分别与基线 `6d865c4e...`、`57dda637...` 一致。`RunClient` 提取到 `client.go`，Windows 仍用 `winio.DialPipeContext`、原管道发现规则及逆序控制台恢复；`server.go` 仅移动 `PipePath`。现有 Windows attach 测试全部可交叉编译。 | 无回归 |
| `6ba0198` | 仅新增 Linux 冒烟脚本与审计文档。 | 无回归 |
| `c3f643a` | `main.go` 经 `platform_windows.go` 保持默认 `powershell.exe`、`pipe`/`pipes` 错误措辞；`attach_notice_windows.go` 输出同样的 PowerShell `& '...' attach N --socket '...'` 提示。`batch/http/input/screenshot/wait` 均为 R100 内容一致的改名，`server.go` 仅提取提示调用。`internal/mcp/tools.json` 与 `scripts/package-release.ps1` 对该范围 `git diff --exit-code` 为 0。 | 无回归 |
| `77df7be` | `config_windows.go` 保留 shell/command 参数与校验；共享 `childEnv` 额外排除显式覆盖的 HTTP 令牌且保留 Windows 大小写不敏感过滤。`spawn_windows.go` 未改动；截图与字体回退语义一致；`manager.go` 仅改用 `terminal.DefaultShell()`。Windows `Terminal` 生命周期提取存在 `stopProcess` 跳过 `closePTY` 及错误顺序问题，已由 `bb73b03` 修复并增加 `process_stop_windows_test.go`。`go.mod` 仅把 `github.com/creack/pty` 从间接改为直接依赖；Windows 目标链接模块集合与基线逐项一致。 | 一项回归，已修复 |
| `1fd6438` | 仅新增 Linux 集成审计。 | 无回归 |

## 复审后验证

以下均在本机 Linux 交叉验证，最终代码头为 `bb73b03`（含其他代理的 `6b12b91`）：

- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o /tmp/tu-win-final-0L550l/terminal-use.exe ./cmd/terminal-use`：退出 0。
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`：退出 0。
- 对 `cmd/terminal-use`、`internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal` 逐包执行 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o <临时路径> <包>`：五包全部退出 0，`internal/terminal` 测试二进制 9.4M。
- `go test -race -count=1 ./internal/terminal ./internal/attach ./internal/mcp ./internal/session`：四包全部通过（5.029s、2.816s、1.700s、1.394s）。这些测试运行于 Linux 目标，不覆盖 Windows 专属文件。
- `git diff --exit-code 5e5a6a6..1fd6438 -- internal/mcp/tools.json scripts/package-release.ps1 tests/p0probe`：退出 0。
- 基线 `go list -deps` 与当前分支的 Windows 目标外部模块清单一致，均含 31 个模块及相同版本。

## 未覆盖与风险

- 本机没有 Windows 真机、Wine 或 PowerShell，所有 `windows/amd64` `.exe` 只完成编译，未实际运行。因此 `TestStopProcessRecordsKillErrorBeforeClosingPTY`、依赖真实 ConPTY 的既有 Windows 测试及需访问拒绝注入的 `TestCloseReportsLiveAccessDenied` 都没有执行；不能以本记录宣称 Windows 真机通过。
- 未运行 PowerShell 打包脚本，也未生成或验收 Windows zip；只核对了脚本未变、嵌入工具契约未变和 Windows 链接模块集合未变。
- 真实 ConPTY、PowerShell/CMD、WSL/SSH、Windows Named Pipe ACL 与真实控制台 Raw Mode 恢复仍依赖 Windows 宿主机验收。Linux race 测试不能替代这些行为验证。
