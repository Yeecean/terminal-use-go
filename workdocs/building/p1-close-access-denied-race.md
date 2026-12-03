# P1 并发退出时的 Windows 拒绝访问

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 1、5 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

并发创建及淘汰会话时，观察到 `TerminateProcess: Access is denied`：进程在关闭操作与真实退出之间竞争。`Close` 现在仅在 Kill 返回 Windows `ERROR_ACCESS_DENIED` 时等待至多 1 秒，且仅在单次进程等待已完成并取得 `ProcessState` 后将该返回视为进程已结束。若没有确认退出，仍保留并返回实际错误；不吞掉权限错误。

使用临时 overlay 将 Kill 的返回固定为拒绝访问：进程已经回收但最终排空发布延迟时，关闭成功；进程仍运行时，等待后返回该错误。进一步的负例只改变一个条件、无条件吞掉拒绝访问时，同一正在运行进程测试失败并退出 1。该覆盖环境使用的 `TestCloseReportsLiveAccessDenied` 在正常无 overlay 运行中明确跳过。

真实快速退出和重复关闭各两轮、会话进程和五个管道句柄释放测试通过；正在开发的并发创建测试连续 8 轮未再出现误报。`go vet ./...`、相关终端测试的无 CGO 与 race 运行通过。该 1 秒等待属于处理 Windows 退出竞态的有界等待，不能保证极端调度延迟下每次都消除误报。
