# P1 进程已回收时的关闭竞态

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 1、5 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

在 Session Manager 并发验收中发现：`xpty.WaitProcess` 已完成 Windows 进程等待并释放 Go 进程句柄，但输出仍在排空、终端的最终 `done` 尚未关闭时，`Close` 调用 `Process.Kill` 会得到 `syscall.EINVAL`，此前将其误报为终止失败。Go 1.27.3 的 Windows `os.Process` 在 `Wait` 后将句柄标记为 released，此时 Kill 返回 EINVAL。

新增独立的进程等待完成通知。Kill 返回 EINVAL 时等待该通知，只有实际取得 `ProcessState` 才把它视为进程已结束；其他错误仍报告。对外提供供后续 Session Manager 使用的完成、输出活动、PID 与尺寸读取入口。

同一路径的受控对照：临时 overlay 在进程回收通知后延迟最终排空发布，确保调用 Close 处于该窗口。修复版通过；只禁用 EINVAL 处理的同一测试报告 `terminate process: invalid argument`，退出 1。另连续两轮各 40 次快速启动并同时关闭，重复关闭和会话句柄回收测试通过；`CGO_ENABLED=0` 测试与 `go vet ./...`、`CGO_ENABLED=1` race 测试通过。
