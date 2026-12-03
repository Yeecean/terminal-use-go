# Windows P0 剩余整改复验

- 类型：Audit（实施者自验，非独立复审）。
- 范围：`fb15387..56ff61c`；依据：`workdocs/plans/p0-windows-review-fixes.md`、`workdocs/plans/p0-windows-remediation.md`。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3、WSL Rocky Linux 9.8；运行产物位于新建临时目录。

本轮原先阻塞的 VT 回写和 SSH 交互，均已取得正反例实测证据。按当前 Windows P0 指令检查，进入 P1 所需的已列门禁在本机验证条件下满足；此前一次句柄计数上升尚未复现或查明原因，应作为风险保留，若再次出现须按失败处理。本次为实施者自验，尚无独立复审。

| 项 | 预期与实际 | 结果 |
| --- | --- | --- |
| VT 回写 | XTVERSION 查询由 ConPTY 子进程发送，经宿主 VT 生成回复并实际写回，同一子进程收到完全一致的 8 字节；只丢弃写回的 overlay 使该项 FAIL、退出 1。CPR、DA1、DSR、OSC 10、DEC 2004、DA3、XTGETTCAP 的观察范围另载文档。 | PASS |
| SSH 交互 | Windows 系统 ssh.exe 连接仅监听回环的 WSL 临时 sshd，校验独立的已知主机密钥；交互输入、退出及本地命令均通过。省略输入、退出、未知主机三项负例均退出 1。 | PASS（本机回环测试主机） |
| 进程及句柄 | 最小实验复现原始 xpty 启动每轮增长 1 个句柄，当前适配 12 轮稳定；模拟等待超时令回收检查失败。3 次完整运行及最终普通、race 运行均稳定，先前一次 148→151 的原因尚不明。 | PASS（保留异常风险） |
| 已完成的 Resize、WSL、历史、快照、中文 PNG、stdio 及许可 | 参见前次阶段核验和本次最终完整运行；依赖清单以两个探针的实际构建记录为准。 | PASS（对应探针范围） |

最终运行（在临时回环 SSH 服务存活时）：`go version` 输出 go1.27.3 windows/amd64；`go list -m all` 成功；`go mod verify` 通过；`go vet ./...` 退出 0；`go test -count=1 ./...` 的 p0probe 包测试通过，mcpsmoke 报 `[no test files]`。`CGO_ENABLED=0` 下两个探针构建成功，终端探针 17 项 PASS、0 BLOCKED、退出 0，stdio 11 项 PASS、退出 0。`CGO_ENABLED=1` 的 `-race` 构建实际运行 17 项 PASS、0 BLOCKED、退出 0，未报告数据竞争；普通运行的六轮句柄为 `[154 154 154 154 154 154]`，race 为 `[167 167 167 167 167 167]`，goroutine 均为 1。

临时 SSH 服务随后停止，仅供该测试的密钥和配置目录已删除。单机回环 SSH 不覆盖不同物理主机、远程网络条件或 T07 两级嵌套；后续按项目验收阶段执行。工作记录：`workdocs/building/p0-review-ssh-interactive.md`、`p0-query-independent-diagnostics.md`、`p0-query-xtversion.md`、`p0-lifecycle-handle-experiment.md`。
