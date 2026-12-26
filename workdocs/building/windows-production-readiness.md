# Windows 生产可用修复与全链路验证

Building · 2026-12-26 · `main`

## 目标

修复剩余测试竞态，为 Windows 实现 `--ssh-credentials` 的 NTFS ACL 私密文件校验与防 TOCTOU 单句柄读取，补齐 Managed SSH 自动密码端到端测试，并完成全仓常规、双层 `-race`、多平台交叉编译及最终发布产物验收，使 `terminal-use-go` 在 Windows `amd64` 上达到可直接投入使用的状态。

## 改动项

### 1. Windows `--ssh-credentials` NTFS ACL 校验与单句柄读取

- 新增 `WINDOWS/amd64/src/sshwin/private_file.go`：
  - 使用纯 `golang.org/x/sys/windows`（`GetFileAttributes`、`CreateFile` + `FILE_FLAG_OPEN_REPARSE_POINT`、`GetFileType`、`GetFileInformationByHandle`、`GetSecurityInfo`、`dacl.AceCount`、`windows.GetAce`），无手写 DLL 绑定。
  - 校验目标及全部祖先目录不含 reparse point / symlink；校验目标是常规磁盘文件；校验 Owner 必须等于当前进程用户 SID；拒绝 NULL DACL；遍历所有 ACE，仅允许当前用户、`NT AUTHORITY\SYSTEM`、`BUILTIN\Administrators` 拥有非零访问掩码，拒绝未知/不受支持 ACE 类型，且要求当前用户拥有读权限。
  - `ReadPrivateFile` 从同一个已验证句柄读取全部字节，杜绝路径替换 TOCTOU 竞态。
- 更新 `internal/platform/platform.go`、`internal/platform/select_windows.go`、`internal/ssh/credential.go`，按既有 `shared -> platform -> implementation` 方向接入 `SSHCheckPrivateFile` 与 `SSHReadPrivateFile`（Linux 与其他平台契约不变）。

### 2. 测试竞态修复与覆盖补齐

- `internal/ssh/password_client_test.go`：`TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes` 改为使用 `term.WaitPattern(waitCtx, "^ready$")`，消除 `<-term.Activity()` 广播通道轮换竞态。
- `internal/ssh/credential_test.go`、`internal/ssh/credential_windows_test.go`：新增 Windows NTFS ACL 单测，覆盖仅当前用户、当前用户 + SYSTEM + Administrators（通过）、`BUILTIN\Users` 可读、`Everyone` 可读、目录路径（拒绝）。
- `internal/mcp/ssh_windows_test.go`、`internal/mcp/ssh_other_test.go`、`internal/mcp/ssh_test.go`：为测试凭据文件设置受保护 DACL（Windows）或 `0600`（非 Windows），验证 Windows 上带 `--ssh-credentials` 的 `ConfigureSSH` 可正常注册全部 17 个工具。
- `WINDOWS/amd64/src/cmd/terminal-use/ssh_password_windows_test.go`：新增 `TestProductManagedSSHPassword`，通过本地内存 `golang.org/x/crypto/ssh` 服务端端到端验证 17 工具注册、`ssh_hosts` 无敏感泄露、`ssh_connect` 返回 `connected` 与 Named Pipe attach 命令、`terminal_wait` / `terminal_type` 往返回显、`terminal_resize` 透传、`ssh_list` 与 `ssh_disconnect`。
- `WINDOWS/amd64/src/cmd/terminal-use/main_windows_test.go`：修复 `terminal_batch` 断言中光标标记 `"▌"` 贴附与 `batch paste` 仅等待 `10ms` 的两处测试抖动。
- `internal/terminal/settle_windows_test.go`：将高并发下管道冷启动较慢的 `1..40 | ForEach-Object` 改为 `for ($i=1; $i -le 50; $i++)` 并设 `Idle: 500ms`。

## 验证

环境：Windows `amd64`，Go `1.27.3 windows/amd64`，MinGW `gcc`（用于 `-race`），发布构建 `CGO_ENABLED=0`。

| 验证 | 结果 |
| --- | --- |
| `go vet ./...` | 通过（退出码 0） |
| `go test -count=1 ./...` | 全部通过（退出码 0，`WINDOWS/amd64/src/cmd/terminal-use` 47.508s，`internal/terminal` 81.890s） |
| `go test -count=5 ./internal/ssh -run TestStartPasswordClientAuthenticatesWithStrictHostKeyAndResizes` | 连续 5 次全部通过（1.433s） |
| `CGO_ENABLED=1 P2_TEST_RACE_EXE=1 go test -race -count=1 ./...` | **全部通过，0 DATA RACE，0 超时**（`WINDOWS/amd64/src/cmd/terminal-use` 88.947s、`internal/terminal` 90.021s、`internal/session` 18.163s、`internal/attach` 13.853s、`internal/mcp` 9.175s、`terminalwin` 4.458s、`internal/ssh` 3.676s、`internal/app` 3.568s） |
| `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` vet + build | 通过（退出码 0） |
| `GOOS=linux GOARCH=arm64 CGO_ENABLED=0` build | 通过（退出码 0） |
| `GOOS=android GOARCH=arm64 CGO_ENABLED=0` vet + build | 通过（退出码 0） |
| `CGO_ENABLED=0 go build -trimpath -o WINDOWS/amd64/bin/terminal-use.exe ./WINDOWS/amd64/src/cmd/terminal-use` | 通过（`--version` 输出 `0.2.1-go.1`） |
| `WINDOWS/amd64/scripts/package-release.ps1` | 通过，生成 `terminal-use-0.2.1-go.1-windows-amd64.zip`（SHA-256: `54a7d9239ae1175f326ebeaeabbbce7bf00f703d5fb378541bef767aac8e6ca3`） |
| `PRODUCT_RELEASE_DIR=...\WINDOWS\amd64\dist\terminal-use go test -v -count=1 ./WINDOWS/amd64/src/cmd/terminal-use -run "TestPackagedRelease\|TestHTTPTransport\|TestHTTPSharedSessionKeepAlive\|TestProductManagedSSHPassword"` | `TestHTTPTransport`（1.76s）、`TestHTTPSharedSessionKeepAlive`（2.95s）、`TestPackagedRelease`（3.06s）、`TestProductManagedSSHPassword`（0.29s）全部通过 |

## 产物与未覆盖项

- 可直接投入使用产物（均在 `.gitignore` 中，不入库）：
  - `WINDOWS/amd64/bin/terminal-use.exe`
  - `WINDOWS/amd64/dist/terminal-use/`（含 `terminal-use.exe`、`skills/`、`THIRD_PARTY_NOTICES.md`、`third_party_licenses/`）
  - `WINDOWS/amd64/dist/terminal-use-0.2.1-go.1-windows-amd64.zip`（含 `.sha256`）
- 仍未执行 / 外部条件限制：
  - `TestProductNestedSSH`：需两个已授权的 SSH 测试端点及凭据环境变量，本机跳过。
  - 真实远端 key/agent 模式端到端、MFA/keyboard-interactive 专门流程、自动重连、物理链路异常及多系统账户场景。
