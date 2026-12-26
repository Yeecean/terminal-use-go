# Windows 真机适配与验证

Building · 2026-12-26 · `main`

## 目标

在 Windows `amd64` 真机完成测试适配修复、全量验证、发布包打包验收，并交叉确认 Linux `amd64` 目标未受影响。

## 修复项

仅修复测试适配与时序问题，未改动生产代码及安全契约：

- `internal/session/resources_windows_test.go`：`06d7223` 重构将 `pty` / `output` 移入 `Terminal.plat`（`*terminalwin.Platform`，已暴露 `PTY()` 与 `OutputFile()` 方法），测试仍反射读取旧字段导致 panic；改为通过 `plat` 字段取出接口值并调用 `PTY()` / `OutputFile()`。
- `internal/ssh/config_test.go`：测试 JSON 中硬编码了 Unix 绝对路径（`/private/ssh/...`、`/private/known_hosts`），在 Windows 下被 `filepath.IsAbs` 拒绝；改为 `testAbsJSONPath` 辅助函数生成平台绝对路径并用 `json.Marshal` 编码。
- `internal/ssh/launcher_security_test.go`：`TestBuildKeyUsesOnlyFixedArgv` 硬编码期望 `-F /dev/null`，而 Windows 下正确生成 `-F NUL`；按 `runtime.GOOS` 选择期望值。
- `internal/mcp/ssh_test.go`：
  - 去掉测试路径拼接时的 `filepath.ToSlash`，直接 `json.Marshal` 平台路径，避免 Windows `C:/...` 被 `validateAbsolutePath` 拒绝为 `must be normalized`。
  - 在 `TestConfigureSSHRegistersToolsAndSupportsPasswordConfiguration` 中尊重既有 P1 契约（`internal/ssh/credential.go` 在非 Linux 平台显式返回 `ErrUnsupportedPlatform`）：非 Linux 下先断言带 `--ssh-credentials` 的 `ConfigureSSH` 返回 `ErrUnsupportedPlatform`，再用不含 `password` 主机的配置验证 17 个工具注册成功，并保留后续 `state.hosts` 与 `launchSpec` 检查。
- `internal/terminal/settle_windows_test.go`：`TestPerformNoOutputAndContinuousTimeout` 在 Windows ConPTY 调度抖动下原参数（`Idle: 200ms`, `MaxWait: 800ms`, `Start-Sleep 100ms`）会提前触发 settle；调整为 `Idle: 400ms`, `MaxWait: 1200ms`, `1..40` 次循环 `Start-Sleep 50ms`。

## 验证

环境：Windows `amd64`，Go `1.27.3 windows/amd64`，发布构建 `CGO_ENABLED=0`。

| 验证 | 结果 |
| --- | --- |
| `go vet ./...` | 通过（退出码 0） |
| `go test -count=1 ./...` | 修复的 4 个包（`internal/mcp`、`internal/session`、`internal/ssh`、`internal/terminal`）及 `WINDOWS/amd64/src/terminalwin`、`internal/app`、`internal/attach` 均通过；`WINDOWS/amd64/src/cmd/terminal-use` 中 `TestProductStdioSessions` 首次出现一次 `terminal_type` 后立即 `terminal_read` 的时序抖动（提示符已显示正确 cwd，输出行未刷出） |
| `go test -v -count=1 ./WINDOWS/amd64/src/cmd/terminal-use -run "TestProductStdioSessions\|TestProductWSLVim\|TestProductNestedSSH\|TestPackagedRelease"` | `TestProductStdioSessions` 通过（16.54s）、`TestProductWSLVim` 通过（5.49s）；`TestPackagedRelease` 当时因未设 `PRODUCT_RELEASE_DIR` 跳过（见下方打包验收）；`TestProductNestedSSH` 因缺少双授权 SSH 端点及测试凭据跳过 |
| `go test -count=3 ./internal/terminal -run TestPerformNoOutputAndContinuousTimeout` | 通过（10.705s），连续 3 次无抖动 |
| `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/... ./linux/...` | 通过（退出码 0） |
| `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c` 编译 `internal/ssh` 与 `internal/mcp` 测试二进制（输出到 `%TEMP%`） | 均通过（退出码 0） |
| `powershell -ExecutionPolicy Bypass -File .\WINDOWS\amd64\scripts\package-release.ps1` | 通过，生成 `terminal-use-0.2.1-go.1-windows-amd64.zip`（SHA-256: `8cfa073de2ef21d8eb95095df293677934ce7b065eff1e3572ae45f343319e13`） |
| `PRODUCT_RELEASE_DIR=...\WINDOWS\amd64\dist\terminal-use go test -v -count=1 ./WINDOWS/amd64/src/cmd/terminal-use -run "TestPackagedRelease\|TestHTTPTransport"` | `TestHTTPTransport` 通过（1.61s）、`TestPackagedRelease` 通过（2.20s） |

## 未执行 / 限制

- `TestProductNestedSSH`：未执行，缺少两个已授权的 SSH 测试端点与凭据环境变量。
- Windows `--ssh-credentials` 自动密码凭据文件的 NTFS ACL 校验仍未实现（当前按契约显式返回 `ErrUnsupportedPlatform`）。
- `TestProductStdioSessions` 首次出现一次 `terminal_type` 后立即 `terminal_read` 的偶发时序抖动，本次未修改该测试。
- `go test -race ./...`：未在本次执行。
- 仍未覆盖：key/agent 模式远程端到端验收、MFA/keyboard-interactive 专门流程、自动重连、物理链路异常及多系统账户场景。
