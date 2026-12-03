# Windows P0 整改验收复审

- 类型 Audit
- 日期 2026-12-02
- 审查提交 `f4ef4f0`，对照实施提交 `b9ad4b9`、`d39a2c3`

原报告将除 SSH 外的 P0 主项判为通过。本次复跑支持 A1 的竞态整改、Windows 无 CGO 构建及 MCP stdio 传输结论。Resize、VT 应答、历史回放和 PNG 检查均在对照中误报通过，另有进程回收、交互场景和许可证据缺口。**当前 P0 尚未通过，进入 P1 的条件仍未满足。** [原验收报告](p0-windows-remediation-acceptance.md) · [整改开发指令](../plans/p0-windows-remediation.md)

## 需要修正的验收结论

1. **A2.3 的 CPR 通过无法证明 VT 回写链路。** `checkTerminalAnswer` 根据回包首尾字节判断 CPR 成功，未关联 ConPTY 输出的查询、VT 生成的应答及回写结果。临时副本在 `TakeResponses` 后丢弃应答，Windows 子进程仍收到 CPR，检查仍打印 `PASS`。应选择确认会到达 VT 的查询，逐段核对收发字节，并让禁用回写的对照失败。当前组合若没有可用查询，应保留链路验证为 `BLOCKED`。 [回包断言](../../tests/p0probe/main.go#L372) · [VT 应答回写](../../tests/p0probe/term.go#L71)
2. **A2.2 的 Resize 检查能在尺寸从未改变时通过。** `startProgram` 已用 `100×20` 创建终端，`checkResize` 随后再次请求 `100×20`。在临时副本将 `Resize` 改为直接返回成功后，子进程与 VT 的尺寸检查仍打印 `PASS`。应先断言一个不同的初始尺寸，再观察改为 `100×20` 后子进程和 VT 的实际变化。备用屏幕和按键检查有独立的实测结果。 [终端创建](../../tests/p0probe/main.go#L162) · [Resize 检查](../../tests/p0probe/main.go#L218)
3. **A2.6 的关闭检查缺少子进程退出与句柄释放证据。** `shutDown` 忽略 `Close` 和 `Kill` 的错误，未等待 Shell 进程退出便固定返回 `childExited=true`，调用方也丢弃了这个值。句柄检查允许三轮后增加 10 个，读数不可用时也直接通过。本次普通运行从 `149` 增到 `155`、竞态运行从 `162` 增到 `168`，均打印 `PASS`。两次复跑都观察到读循环返回，句柄增长原因仍待核实。应记录实际退出和回收结果，并在命令进程退出、输出排空后重新读取最终画面。 [关闭逻辑](../../tests/p0probe/term.go#L241) · [命令退出检查](../../tests/p0probe/main.go#L588) · [资源断言](../../tests/p0probe/main.go#L601)
4. **A4 还缺 WSL 与 SSH 的交互验收。** WSL 用例把命令交给 `wsl.exe -e bash -lc` 一次性执行，本次确认了实际输出及返回后 PowerShell 可用。SSH 也把远程命令附在启动请求上。指令要求进入嵌套会话后单独发送输入，再显式退出。应补齐该序列，SSH 实测还需授权环境。原报告所称「补齐环境变量即可关闭」缺少依据。 [WSL 用例](../../tests/p0probe/main.go#L649) · [SSH 用例](../../tests/p0probe/main.go#L680) · [交互验收要求（第 3 节）](../plans/p0-windows-remediation.md)
5. **A2.4、A2.5 的历史与模式断言会漏掉状态丢失。** `historyOrdered` 在 `SB-40` 还留在屏幕时只要求 `SB-01` 存在，实测逆序样本 `SB-02`、`SB-01` 也返回真。快照断言只比较历史行数和 ANSI 的插入、换行模式。对照将首条历史的首字符从 `P` 改为 `!`，回放后的字符确已改变，`snapshot-replay` 仍打印 `PASS`。应比较区分度足够的历史文本、顺序和单元格，并显式启用和核对选定的终端模式。中文字体覆盖与 PNG 渲染目前使用不同的网格，渲染调用也未带回退字体，需用同一份包含中文的画面验证。 [画面及历史断言](../../tests/p0probe/main.go#L423) · [快照断言](../../tests/p0probe/main.go#L530) · [读取模式](../../tests/p0probe/term.go#L181)
6. **stdio 的可解码 PNG 断言误报。** 服务与客户端都用 `png.DecodeConfig` 检查图像，这个接口只读取图像配置。把生成的 PNG 从 56,583 字节截为 28,292 字节后，`png.Decode` 返回 `not enough pixel data`，`stdio-call-image` 仍打印 `PASS`，冒烟进程退出 `0`。传输和子进程正常退出的实测仍成立。应对客户端收到的 PNG 做完整解码，并用截断文件验证失败退出。 [服务端检查](../../tests/p0probe/mcpsmoke/main.go#L77) · [客户端检查](../../tests/p0probe/mcpsmoke/main.go#L180)
7. **4.4 的许可清单缺少 MCP 探针实际使用的模块。** `go version -m` 显示终端探针有 22 个依赖模块，MCP 探针有 9 个，其中 7 个未纳入现有清单。遗漏项为 Go SDK、`google/jsonschema-go`、`segmentio/asm`、`segmentio/encoding`、`yosida95/uritemplate/v3`、`golang.org/x/oauth2` 和 `golang.org/x/time`。Go SDK v1.9.0 的 `LICENSE` 说明其正从 MIT 转向 Apache-2.0，仍有 MIT 贡献。应按两份构建清单补齐许可和随附声明要求，涵盖 SDK 的实际许可。 [现有许可清单](../building/p0-stdio-build-license.md#依赖许可) · [Go SDK v1.9.0 LICENSE](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.0/LICENSE)

## 本次核验

Windows build 26200、amd64、Go `go1.27.3`。使用 `f4ef4f0` 的源码重新构建，将可执行文件和对照材料放到临时目录。

| 检查 | 结果 |
| --- | --- |
| `CGO_ENABLED=0` 构建、运行两个探针 | 均退出 `0`。终端探针另报告 DA1、SSH 为 `BLOCKED`。正常输入下 MCP 内存与 stdio 合计 11 项打印 `PASS`。 |
| `CGO_ENABLED=1` 构建 `p0probe`（`-race`）并实机运行 | 退出 `0`，未报告数据竞争，支持 A1 整改结论。 |
| `go mod verify`、`go vet ./...`、`go test ./...` | 前两项通过。`go test` 的两个包均报告 `[no test files]`，证据为编译成功。 |
| A3 的三个 JavaScript 文件与 Git 补丁检查 | `node --check` 及 `git diff --check a35e7df..f4ef4f0` 通过。本次未重新采集上游 Attach、51 会话基准。 |
| 缺陷对照 | 在临时 Go overlay 中跳过 Resize、丢弃 VT 回包或更改快照历史。另用独立目录中的截断 PNG 复验 MCP 程序。各对照结果见相应发现。 |

本次确认了 WSL 单次执行路径，SSH 仍为 `BLOCKED`。A3 的重新采集及完整 Go Attach 仍按 P2 范围验收。P0 需补齐上述证据，再按现行指令复核进入 P1 的条件。 [Windows P0 整改开发指令](../plans/p0-windows-remediation.md)
