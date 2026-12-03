# Windows P0 最终验收与 P1 交接

- 类型 Audit（实施后复验）
- 核验提交 `7547c5f`
- 环境 Windows 11 build 26200、amd64、Go `go1.27.3`

**Windows P0 通过，进入 P1 终端核心与会话阶段。** `757b888` 列出的五项发现已整改，实际触发缺陷的对照均得到预期结果。普通版在 56 和 139 字符工作目录中各通过 17 项，竞态版也通过 17 项。三次均退出 `0`，`BLOCKED` 为 0。 [复审发现](p0-remaining-work-report-review.md) · [实施与复现](../building/p0-final-probe-fixes.md) · [P0 交接条件](../plans/p0-windows-remediation.md)

| P0 验收项 | 验收结果 | 证据 |
| --- | --- | --- |
| 上游基准 | PASS | 版本固定为 `v0.2.1`、`df3a3d4531dbb63ece50ce534a5044bcca017c68`。仓库内五份 Windows 样本通过 JSON 解析，`tools/list` 含 13 个不同的工具。采集沿用固定版本的现有证据。 [基准说明](../../tests/testdata/upstream/README.md) |
| A1 并发 | PASS | `go test -race -count=1 ./...` 通过，竞态构建实机退出 `0`，无数据竞争报告。普通 Go 单测与 `go vet`、`go mod verify` 也通过。 |
| PowerShell、CMD、Resize 与全屏程序 | PASS | 两种 Shell 执行结果通过，CMD 在 139 字符路径仍以短提示符就绪。Console 与 VT 从 `80×24` 变为 `100×20`。交互程序接收按键、进出备用屏幕且恢复主屏。 |
| VT 查询和写回 | PASS | XTVERSION 查询 `1b5b3e71` 到达宿主 VT，生成并写回 `1b503e7c76741b5c`，同一子进程收到一致的 8 字节。替换成 DA3、丢写回或缺应答均退出 `1`。验证范围为当前 Windows build 和依赖组合下的该查询。 |
| 中文、颜色、历史和快照 | PASS | 中文单元格宽为 2，整行红色标记、软换行、40 条历史顺序、独立 VT 的历史与光标及 DEC 2004 回放均通过。蓝色对照触发颜色和 PNG 检查失败。 |
| 进程退出与资源回收 | PASS | Command Session 实际退出码为 `3`，退出后可读最终画面。活动 Shell 的每轮退出和读循环结束均已确认，目标进程句柄 `1→0`，四个 ConPTY 管道端点 `4→0`。故意保留第一个计量轮的一个进程句柄时，检测结果为 `2→1`，`release-on-close` 失败且退出 `1`。 |
| A4 WSL 与授权 SSH | PASS | 实际交互进入、单独执行命令、显式退出并继续原 PowerShell。SSH 使用本机 WSL 的受控回环服务和严格主机密钥校验，含空格的已知主机路径通过，空文件对照退出 `1`。临时测试服务及密钥已清理。 |
| Windows 构建与真实 stdio | PASS | `CGO_ENABLED=0` 下两个探针均从当前源码构建。实际 MCP 子进程 11 项通过，完整解码 `1700×660` PNG，子进程正常退出。缺图和从 102169 字节截至 51084 字节的 PNG 均使客户端退出 `1`。`mcpsmoke` 单独依靠实机验证，Go 测试结果为 `[no test files]`。 |
| 依赖及字体许可 | PASS | `go version -m` 分别列出 22 和 9 个模块，合计 29 个，与锁定版本的许可清单吻合。Go Mono 声明和运行时读取 Windows 字体的分发条件已记录。 [许可清单](../building/p0-review-licenses.md) |

总句柄数在三个正例中均于首个计量轮增加 1，此后各轮稳定。会话退出、管道关闭及目标进程的核验每轮通过。历史 `148→151` 波动仍无归因。Attach 和 51 会话本次沿用既有样本，A3 与完整 Go Attach 按 P2 验收，远端网络与两级 SSH 按 T07 整体验收。 [上次阶段记录](p0-windows-review-fixes-progress.md) · [V1 开发指令](../plans/v1-development-instructions.md)
