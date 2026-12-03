# P1 Windows Shell 配置与命令包装

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 1 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

新增 `internal/terminal.Config` 及内部命令构造：默认 PowerShell；按 shell 可执行文件名识别 PowerShell/pwsh、CMD 和其他 shell。交互式 PowerShell 使用 `-NoLogo`；Command Session 复用上游 `-Command` 包装以传递 `$LASTEXITCODE`，CMD 使用 `/d /s /c`，其他 shell 沿用 `-l`、`-c` 约定。PowerShell 与 CMD 忽略 login。子进程继承当前环境并按 Windows 大小写不敏感规则覆盖；拒绝无效的环境变量名或 NUL 值。工作目录仅传给子进程。

Windows 实测发现 CMD `/s /c` 中含引号的重定向目标不能直接使用通用 CreateProcess 参数转义；使用 CMD 所需的外层引号构造原生命令行。产品根模块测试通过真实 ConPTY 启动 PowerShell 和 CMD，验证继承环境覆盖、含空格工作目录、管道与含空格的重定向文件、子进程退出码 3，以及父进程环境未改变。额外检查绝对 shell 路径识别、参数保留和非法环境变量。实际带空格的 shell 可执行文件路径及完整终端实例将在后续生命周期集成中继续验证。

在 `CGO_ENABLED=0` 下运行 `go test -count=2 ./...`、`go vet ./...`，在 `CGO_ENABLED=1` 下运行 `go test -race -count=1 ./...`，均通过。此步骤只实现配置与命令包装，不宣称 P1 生命周期或会话管理完成。
