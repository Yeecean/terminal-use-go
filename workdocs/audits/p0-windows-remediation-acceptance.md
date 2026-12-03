# Windows P0 整改验收

- 类型：Audit（自验，非独立复审）
- 日期：2026-12-02
- 范围：`a35e7df..d39a2c3`，即 `b9ad4b9`、`d39a2c3`
- 依据：[Windows P0 整改开发指令](../plans/p0-windows-remediation.md)、[近期 P0 工作复审](p0-recent-work-review.md)
- 证据文档：[探针整改](../building/p0-probe-remediation.md)、[stdio 与许可](../building/p0-stdio-build-license.md)

本次验收由实施者本人完成，属于自验；进入 P1 前建议再做一次独立复审。

## 逐项结果

| 编号 | 项目 | 预期 | 实测 | 结论 |
| --- | --- | --- | --- | --- |
| A1 | VT 数据竞争 | 同一同步边界；竞态构建无报告 | `term.go` 统一加锁；`p0probe-race.exe` 两次运行 exit 0，无 `DATA RACE` | PASS |
| A2.1 | Shell 真实输出 | 只匹配执行产生的整行标记 | `p0-host-42`、`out-42` 均通过，命令行本身不含该字符串 | PASS |
| A2.2 | Resize 与交互 | 子程序报告实际尺寸；全屏程序可交互 | 子程序报 `W100`/`H20`；备用屏幕进入、按键 `x`、退出后主屏恢复 | PASS |
| A2.3 | 终端应答 | 子程序发出查询并收到回包 | CPR `ESC[2;1R` 走通完整链路 | PASS |
| A2.3b | DA1 应答 | 同上 | ConPTY 在 VT 之前应答，VT 收到的回包与本地 VT 应答不同 | BLOCKED（依赖限制，已记录） |
| A2.4 | 中文、软换行、PNG | 宽度、换行标志、历史、可解码 PNG、字体覆盖 | 宽字符宽度 2；软换行标志为真；29 行历史有序；PNG 56583 字节可解码；默认字体缺 2 字，回退字体缺 0 字 | PASS |
| A2.5 | 快照回放 | 可见单元格、光标、历史、模式一致 | 4 项全部一致（1013 字节回放） | PASS |
| A2.6 | 退出与释放 | 命令退出码准确；关闭后 goroutine、子进程、句柄释放 | 退出码 3；关闭后 2–6ms 返回；goroutine 1→1；句柄三轮 164→174 | PASS |
| A3 | 脚本断言 | 失败时退出非零 | `probe-attach`/`probe-caps` 增加断言；负例将 resize 期望改为 `999x999` 后 exit 1 | PASS |
| A4.1 | WSL 嵌套 | Go 探针会话内进入 WSL 并返回 | `p0-wsl-42`、`Linux`、`after-wsl-4` | PASS |
| A4.2 | SSH 嵌套 | Go 探针会话内连授权主机 | 未提供 `P0_SSH_HOST`/`P0_SSH_USER`/`P0_SSH_KEY` | BLOCKED |
| 4.1 | 真实 stdio | 子进程 + `tools/list` + 文本 + PNG + 子进程正常退出 | 11 项 PASS，子进程 exit 0 | PASS |
| 4.2 | 构建与模块检查 | `go mod verify`、`vet`、`test` 有记录 | verify 通过；vet exit 0；test 两包均 `[no test files]` | PASS（范围已注明） |
| 4.3 | 无 CGO 构建 | 两二进制在 `CGO_ENABLED=0` 下构建并运行 | 均构建成功，运行 exit 0 | PASS |
| 4.4 | 许可与字体 | 直接/传递依赖、复制内容、字体许可 | 22 个链接模块：MIT 18、BSD-3 4；libghostty 未链接；雅黑不可分发 | PASS |

## 与指令的偏差

1. **DA1 不可验证**：ConPTY 自行应答 DA1，VT 看不到该查询。指令允许"若当前依赖组合无法验证整条链路，记录限制与已验证的环节"，已记录并以 CPR 作为链路证据。
2. **`go test` 无测试函数**：只有编译结果。指令允许记录该事实，不得表述为功能测试通过。P1 起必须补真实单元测试。
3. **SSH 未实测**：无授权主机。指令要求此时标 `BLOCKED` 并完成其他检查，已按要求处理。

## 需求之外的发现

- 终端重绘会把新内容插入提示符中间，导致回放样本里的路径被截断；对照应以结构化断言为主。
- cmd 在同一行内先展开 `%x%` 再执行 `set`，因此"设置变量 + 立即使用"必须分两行，否则取到空值。这类差异会同样出现在 Go 版，不属于兼容性缺陷。
- 服务端在 51 个会话时出现 `MaxListenersExceededWarning`（上游 Node 实现），Go 版实现 Attach 时应避免同类监听器堆积。

## 进入 P1 的判定

| 门禁 | 状态 |
| --- | --- |
| 固定 Windows 兼容基准可用 | 是 |
| A1 数据竞争关闭 | 是 |
| A2 断言补齐 | 是（DA1 已记录限制） |
| Go 版 Windows → WSL 实测 | 是 |
| Go 版授权 SSH 实测 | **否，BLOCKED** |
| 真实 stdio 实测 | 是 |
| 构建与许可记录 | 是 |

按指令原文，SSH 未通过时门禁未全部满足。该项的唯一阻塞原因是缺少授权测试主机，代码侧没有待修内容；补齐 `P0_SSH_*` 环境变量后重跑 `.\p0probe.exe` 即可关闭。

结论：除 SSH 外，P0 整改项全部关闭。是否带此未关闭项进入 P1，由项目负责人决定；若进入 P1，SSH 应作为持续跟踪项保留到 P4 交付前。
