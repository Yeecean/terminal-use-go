# Windows P0 剩余问题整改工作报告

- 类型：Building
- 日期：2026-12-02
- 工作范围：`fb15387..ecf0541`，对应 Windows P0 复审后尚未关闭的 SSH 交互、终端应答和进程回收问题。
- 执行依据：[Windows P0 复审整改指令](../plans/p0-windows-review-fixes.md)；上一阶段状态：[阶段核验](../audits/p0-windows-review-fixes-progress.md)。

## 结果与范围

本轮完成了三个剩余问题的实现、Windows 实测和针对性负例：SSH 交互往返可用；找到经 ConPTY 透传至宿主 VT 的 XTVERSION 查询并验证了实际回写；定位并验证了原始 xpty 启动路径中的进程句柄增长，并补上等待超时失败判定。

根据本机验证条件，现行 Windows P0 指令中进入 P1 的已列门禁已取得通过证据。本轮验收由实施者自验，**尚未进行独立复审**。一次旧的完整探针运行出现句柄数由 148 增至 151，后续未复现，原因仍未确定；不能将其表述为已查明或绝不会再次发生。

这是一轮 P0 探针和验收整改。它不代表 Go 产品的 P1–P4 功能已经实现或交付。

## 环境和范围

| 项目 | 本次条件 |
| --- | --- |
| 宿主 | Windows 11 build 26200，amd64；原生 Windows ConPTY |
| 运行时 | Go `go1.27.3 windows/amd64` |
| 关键依赖 | `github.com/charmbracelet/x/xpty v0.1.4`、`github.com/charmbracelet/x/conpty v0.2.0`、`tuios.dev/vt v0.3.3` |
| SSH 测试端 | 本机 WSL Rocky Linux 9.8，临时 OpenSSH 服务，仅监听回环地址 |
| 参考版本 | 上游 terminal-use `v0.2.1`，提交 `df3a3d4531dbb63ece50ce534a5044bcca017c68` |

## 已完成工作

### SSH 交互往返

修改 `tests/p0probe/main.go` 中的 SSH 检查：从探针创建的 Windows PowerShell 会话启动系统 `ssh.exe -tt`，启用严格主机密钥校验；等待内层交互提示符后，单独发送命令并核对其整行输出，随后单独发送 `exit`，等待外层提示符，再核对本地命令输出。支持通过 `P0_SSH_PORT` 和 `P0_SSH_KNOWN_HOSTS` 指定测试端口及专用主机密钥文件。

实测使用临时客户端密钥、独立已知主机文件和仅监听本机回环地址的 WSL sshd。正例通过；分别省略远端输入、显式退出，以及使用空的已知主机文件时，探针均退出 1。临时服务、测试密钥和配置目录已清理。

该实测不覆盖另一台物理主机、真实远程网络或 T07 两级 SSH 嵌套。实现和详细测试条件见 [SSH 交互记录](p0-review-ssh-interactive.md)。该记录当时所写的 VT 回写阻塞状态已由下节的后续实测更新。

### 终端查询与 VT 回写

新增 `tests/p0probe/query.go` 和 `query_test.go`：每个查询启动独立 ConPTY 子进程，只发一次查询；累积读取并识别完整 CSI、OSC 或 DCS 帧；记录宿主 PTY 原始输出、VT 生成的应答、实际写回及同一子进程收到的响应。写入不足按错误处理，子进程读取超时后退出。

先后检查 CPR、DA1、DSR、OSC 10、DEC 2004、XTVERSION、DA3 和 XTGETTCAP。XTVERSION 的查询 `1b5b3e71` 在宿主 PTY 输出中可见，VT 生成的 `1b503e7c76741b5c` 完整写回，子进程收到相同 8 字节。临时 overlay 只丢弃该回复的 PTY 写入时，子进程超时，`terminal-answer` 报失败，探针退出 1。

结果只证明当前 Windows build 和依赖组合下的 XTVERSION 路径，不表示所有查询都会透传。各查询观察见 [独立查询诊断](p0-query-independent-diagnostics.md) 和 [XTVERSION 实测](p0-query-xtversion.md)；前者的整体 BLOCKED 结论已被后者更新。

### 进程等待和句柄回收

修改 `tests/p0probe/term.go` 和 `main.go`：记录关闭、进程等待、回收或读取超时造成的清理失败；即使子进程随后被回收，`release-on-close` 也必须失败。

在独立临时程序中重复 `Start → Wait → Close` 并测量本进程句柄：原始 `xpty.Start` 预热后每轮增加一个句柄；当前已修正的启动适配连续 12 轮稳定。临时 overlay 模拟首次等待通知超时，`cleanup-wait` 和 `release-on-close` 均报告失败，进程退出 1；后续回收通知仍被等待。

之后连续三次完整探针运行的六轮句柄数分别为 `[148 148 148 148 148 148]`、`[148 148 148 148 148 148]`、`[160 160 160 160 160 160]`。此前一次 `[148 148 148 148 151 151]` 未复现，原因不明；当前检查保留严格失败判据。详情见 [句柄实验记录](p0-lifecycle-handle-experiment.md)。

## 最终验证

最终验证在临时 SSH 服务存活期间、新建的独立运行目录中执行：

| 验证 | 实际结果 |
| --- | --- |
| `go version`、`go list -m all`、`go mod verify` | 版本和模块清单已检查；模块完整性验证通过 |
| `go vet ./...` | 退出 0 |
| `go test -count=1 ./...` | `p0probe` 测试通过；`mcpsmoke` 为 `[no test files]`，只证明该包编译成功 |
| `CGO_ENABLED=0` 构建和运行终端探针 | 构建成功；17 项 PASS、0 BLOCKED、退出 0 |
| `CGO_ENABLED=0` 构建和运行 MCP 冒烟程序 | 构建成功；11 项 PASS、退出 0；接收的 PNG 完整解码 |
| `CGO_ENABLED=1`、`-race` 构建并运行终端探针 | 17 项 PASS、0 BLOCKED、退出 0，未报告数据竞争 |
| 句柄与 goroutine | 最终普通运行六轮为 154 个句柄，race 运行六轮为 167 个句柄；两次均为 1 个 goroutine |

上述 SSH 正例依赖当时的临时服务；服务和密钥已经清理，重新执行需要另行准备授权测试端与主机密钥。探针在存在 `BLOCKED` 时仍可能退出 0，因此复验必须同时检查各项状态，不能只看退出码。完整结果与适用范围见 [P0 剩余整改复验](../audits/p0-windows-remaining-fixes-verification.md)。

## 提交记录

| 提交 | 工作内容 | 对应记录 |
| --- | --- | --- |
| `e763e71` | 实现并验证 SSH 交互往返 | `workdocs/building/p0-review-ssh-interactive.md` |
| `7524604` | 独立采集终端查询与 VT 应答证据 | `workdocs/building/p0-query-independent-diagnostics.md` |
| `5eb3cda` | 验证句柄释放和等待超时失败路径 | `workdocs/building/p0-lifecycle-handle-experiment.md` |
| `56ff61c` | 验证 XTVERSION 完整回写及禁用写回负例 | `workdocs/building/p0-query-xtversion.md` |
| `ecf0541` | 记录本轮自验和 P1 门禁判断 | `workdocs/audits/p0-windows-remaining-fixes-verification.md` |

## 后续跟踪

1. 继续关注此前一次无法解释的句柄上升；再次出现时保留现场并排查，资源检查不得忽略失败。
2. 在后续验收中覆盖另一台物理主机上的 SSH、远程网络条件和 T07 两级嵌套。
3. P1 按 Windows 范围实现终端与会话核心；空闲回收和 P2 的多客户端 Attach、慢客户端与 Raw Mode 按既有计划继续验证。
4. 发布前按产品实际构建重新核对第三方许可及字体声明。当前许可清单覆盖的是探针构建，见 [依赖许可记录](p0-review-licenses.md)。
