# P1 统一等待请求与零超时检查

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 4 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

新增 `Terminal.WaitFor`，统一接收 `command`、`quiet` 和优先于模式的 `pattern`；默认请求超时 30000ms、允许 0–600000ms，静默时间默认在 quiet 模式为 1000ms、其他模式为 300ms，范围 0–10000ms。`timeoutMs=0` 只检查一次现有条件；请求自身超时返回 `TimedOut` 和可读画面，调用方 Context 取消返回取消错误。Command Session 使用真实退出及最终画面；Windows Shell 仍返回静默降级标志。

Windows 实机测试覆盖已出现的 pattern 在零超时立即匹配、pattern 优先于 `quiet=0`、零静默立即完成、命令仍运行时零超时、正常命令退出码 3 与最终画面、短超时、取消、非法模式、非法正则和上下限。临时 overlay 跳过 pattern 分支时，同一即时匹配测试失败并退出 1。无 CGO 相关测试两轮、`go vet ./...` 和 race 相关测试通过。JavaScript 正则尚有未覆盖差异及约 100ms 单次匹配限制，详见 `workdocs/building/p1-pattern-utf16-compatibility.md`。
