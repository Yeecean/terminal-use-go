# P0 复审整改：进程与 ConPTY 回收

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 1 节。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3、xpty v0.1.4、conpty v0.2.0。

成功启动的进程由单个后台 `xpty.WaitProcess` 等待并发布结果，命令退出与清理共用完成通知。重复关闭保留第一次关闭结果；关闭后等待真实子进程与读取协程，超时时尝试终止子进程并再次等待。Windows 侧使用 `Spawn` 获得原始进程句柄，取得 Go 进程对象后关闭原始句柄，启动失败分支尝试终止、等待并释放句柄。

命令会话等待进程实际退出、等待末行、关闭 ConPTY 并等待读取协程返回，再检查冻结画面的整行 `p0-cmd-exit` 和退出码 3。活动 Shell 关闭检查预热一轮后再运行六轮，逐轮记录进程等待、读取错误、句柄和 goroutine 数。正常运行六轮均为 154 个句柄、1 个 goroutine；`-race` 运行六轮均为 167 个句柄、1 个 goroutine，无数据竞争报告。上述运行均退出 0；读取返回 Windows 的 `ERROR_INVALID_HANDLE`，符合关闭 ConPTY 后的预期。

临时 Go overlay 在真正关闭之后注入关闭错误，同一 `release-on-close` 断言报告失败，探针退出 1。`go test ./...` 仅编译（两个包无测试文件），`go vet ./...` 通过。

本轮未单独运行最小 `Start → Wait → Close` 试验，也未构造等待超时的负例；句柄稳定结果来自完整探针的六轮实测。生命周期错误路径及最终 P0 验收仍需复审，不能据此认定全部复审问题已关闭。
