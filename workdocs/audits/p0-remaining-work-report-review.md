# Windows P0 剩余整改工作报告复审

- 类型 Audit
- 日期 2026-12-02
- 审查对象 `7c38d92`，对应实施与自验范围 `fb15387..ecf0541`

`7c38d92` 汇总了 SSH 交互、VT 回写和 ConPTY 句柄整改。该提交只包含工作报告，提交正文附摘要和仓库相对路径。复审重现了报告中的本机正例，也确认了原始 xpty 启动路径的进程句柄已由当前适配释放。**P0 独立验收仍需整改，P1 交接暂缓。** 回收与终端应答存在可复现的漏检，SSH 与 CMD 在有效 Windows 路径上会误判。 [原工作报告](../building/p0-remaining-work-report.md) · [实施者自验](p0-windows-remaining-fixes-verification.md) · [验收依据](../plans/p0-windows-review-fixes.md)

## 需要修正

1. **回收检查会放过第一轮计量中留下的句柄。** `checkRelease` 丢弃预热轮计数，再用第一个计量值比较其余五轮。对照在第一轮计量时对同一个测试 Shell 另取一个进程句柄，保留到验收判断完成。Windows 句柄枚举确认该句柄在子进程退出后仍打开，计数从预热轮的 `145` 增至 `147`，后六轮均为 `147`，`release-on-close` 仍通过，完整探针退出 `0`。应按会话验明子进程及 ConPTY 所持句柄在每轮关闭后均已释放，同时记录预热后的基线和不同类别的计数。保留此单次额外句柄作为失败对照。 [回收断言](../../tests/p0probe/main.go#L587) · [原句柄实验](../building/p0-lifecycle-handle-experiment.md)
2. **VT 写回检查接受与查询不对应的应答。** `verifiedQuery` 比较生成、写入和收到的字节，参考 VT 的应答只写进日志。XTVERSION 正例收到 `1b503e7c76741b5c`。临时构建把该应答替换为 DA3 帧 `1b50217c31313232333334341b5c`，字节经同一个 ConPTY 写到子进程，`terminal-answer` 仍报 `PASS`，退出 `0`。应把应答与具体查询绑定，至少核对 XTVERSION 的 DCS 类型及预期版本内容。已透传且预期有回复的查询缺失应答时也应失败。保留错误帧和丢弃写回两种对照。 [应答比较](../../tests/p0probe/query.go#L97) · [查询结果判定](../../tests/p0probe/query.go#L174) · [XTVERSION 记录](../building/p0-query-xtversion.md)
3. **`P0_SSH_KNOWN_HOSTS` 路径含空格时连接失败。** 在同一授权回环服务上，原文件通过，将完全相同的文件复制到路径含 `space case` 的目录后，仅替换该环境变量，探针报告 `remote interactive shell prompt missing` 并退出 `1`。Windows PowerShell 5.1 下的 OpenSSH 详尽日志显示，`UserKnownHostsFile` 的值被拆成结尾为 `space` 和开头为 `case` 的两个文件名，主机密钥校验失败。应按 OpenSSH 配置规则引用路径值并保留 `StrictHostKeyChecking=yes`，对含空格路径和未知主机分别复验。 [SSH 参数构造](../../tests/p0probe/main.go#L817) · [原 SSH 实测](../building/p0-review-ssh-interactive.md)
4. **CMD 就绪判断依赖提示符能放进一行。** 审查从长度为 109 字符的有效临时目录运行已提交的探针，CMD 已输出启动横幅，却在 `shell-cmd` 报 `no prompt`。该判断在 100 列的画面中按单行寻找整个工作目录加 `>`，即使 CMD 正常也无法匹配。应使用短且固定的就绪标记，在短路径和超过终端宽度的路径下验证同一个 CMD 执行断言。 [CMD 就绪判断](../../tests/p0probe/main.go#L198)

## 应补强的断言

5. **中文 PNG 用例只检查行中存在非默认色。** 将 `-ForegroundColor Red` 改成 `Blue` 后，`colour-cells` 和 `screenshot-png` 仍通过。去掉颜色参数时两项正确失败。若要支持工作记录中红色 `COLOR-42` 的结论，应比较标记对应单元格的预期前景色，并保留错色对照。中文覆盖、回退字体与 PNG 解码在本次正例中都通过。 [颜色断言](../../tests/p0probe/main.go#L448) · [中文 PNG 记录](../building/p0-review-cjk-png.md)

## 独立复验记录

Windows 11 build 26200、amd64、Go `go1.27.3`。从 `7c38d92` 的 Git 归档重新构建。使用短路径的临时运行目录跑基线，在本机 WSL Rocky Linux 9.8 启动仅监听回环的独立 OpenSSH 服务，使用临时密钥及已知主机文件，复验后停止服务并确认端口关闭。改动探针行为的对照使用临时 Go overlay，结果与基线分别记录。

| 检查 | 结果 |
| --- | --- |
| `go list -m all`、`go mod verify`、`go vet ./...`、`go test -count=1 ./...` | 通过。主包单测通过，`mcpsmoke` 报 `[no test files]`。 |
| `CGO_ENABLED=0` 构建并运行 `p0probe` | 两次正常运行各 17 项 `PASS`、0 项 `BLOCKED`、退出 `0`。Resize 两端 `80×24 → 100×20`，WSL 及回环 SSH 交互返回，Command Session 实际退出码为 `3`。后六轮总句柄分别为 `152`、`158`，各轮 goroutine 数为 `1`。 |
| `CGO_ENABLED=1`、`-race` 构建并运行 `p0probe` | 17 项 `PASS`、0 项 `BLOCKED`、退出 `0`，未报告数据竞争。后六轮为 `165` 个句柄、`1` 个 goroutine。 |
| ConPTY 启动适配 | 在最小实验中用本进程的句柄表按子进程 PID 核对。原始 `xpty.Start` 在十轮中每轮留下一个 `Process` 句柄，当前 `startOnPty` 十轮均为零。模拟第一次等待通知超时，`cleanup-wait`、`release-on-close` 均失败，进程退出 `1`。报告中的旧 `148→151` 变化仍无归因。 |
| VT 回写 | 正例观测到 `1b5b3e71` 透传、`1b503e7c76741b5c` 生成并完整写回，子进程收到相同 8 字节。只丢弃写回时读超时、`terminal-answer` 失败，退出 `1`。 |
| SSH 交互 | 分别省略远端输入、显式退出，及使用空的已知主机文件，均使 `ssh-nested` 失败、探针退出 `1`。空文件仍为零字节。 |
| stdio 及 PNG | `CGO_ENABLED=0` 构建成功。用本轮的 `1700×660` 截图走实际子进程，11 项通过、退出 `0`。缺图及将 PNG 从 101730 截至 50865 字节均退出 `1`，截断文件在客户端报告像素数据不足。 |
| 依赖清单 | 复建后二进制分别含 22、9 个链接模块。合计 29 个模块逐项匹配许可记录中的版本和构建归属，含 Go SDK v1.9.0 的 Apache-2.0 与 MIT 声明。 [许可清单](../building/p0-review-licenses.md) |

范围为当前 Windows build、依赖组合和本机回环 SSH。不同物理主机、实际远程网络和两级 SSH 仍待既有阶段验收。历史、快照、Resize 和 WSL 的早期负例本次沿用仓库证据，并重跑了正常路径。 [阶段核验](p0-windows-review-fixes-progress.md)
