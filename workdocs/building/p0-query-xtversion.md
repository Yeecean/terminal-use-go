# P0 终端应答：XTVERSION 完整回写链路

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3，xpty v0.1.4、conpty v0.2.0、vt v0.3.3。

在此前五种查询之外，增加 XTVERSION（`CSI > q`）、DA3 和 XTGETTCAP，并支持逐块识别 DCS 应答帧。每项仍用独立子进程，采集原始 PTY 输出、VT 应答、实际写回与同一子进程收到的完整帧。

XTVERSION 在 Windows ConPTY 上成功透传：子进程发出 `1b5b3e71`，宿主原始 PTY 输出包含同一序列；VT 生成 `1b503e7c76741b5c`，成功写回完整 8 字节、无错误，同一子进程收到 `1b503e7c76741b5c`。因此完整链路通过。DA3 未在宿主输出观察到，子进程收到 `1b50217c30303030303030301b5c`；XTGETTCAP 未在宿主输出观察到，子进程无应答并超时。这些差异按各查询记录，不以其中一个查询代替其他查询的兼容性结论。

临时 overlay 保留 XTVERSION 查询解析和 VT 生成，只丢弃该 VT 回复的实际 PTY 写入。结果原始查询及 VT 应答仍在，写回为空、子进程读超时，`terminal-answer` 报 FAIL，探针退出 1。恢复正常实现后 Windows 运行显示该项 PASS。`TestTerminalFrame` 增加拆分及完整 DCS 帧；`go test ./...` 和 `go vet ./...` 通过。

该证据覆盖当前 Windows build 与上述依赖组合，不能推断所有终端查询都会透传。原先 `workdocs/building/p0-query-independent-diagnostics.md` 的五项观察仍然成立，其中整体 BLOCKED 结论已由本次 XTVERSION 正反例更新。
