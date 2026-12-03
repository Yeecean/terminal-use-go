# P0 复审整改：滚动历史顺序

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 4.1 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3。

同一 ConPTY 内先输出 `SB-01` 至 `SB-40`，再输出 30 行填充，等待完整的 `FILL-30` 输出后只从滚动历史中按整行提取编号。断言要求 40 项完整、恰好出现一次且顺序一致。

Windows 实测历史 64 行，序列检查通过，探针退出 0。临时 overlay 只交换 `SB-02`、`SB-03`，保留 `SB-01` 和总行数，同一检查失败，探针退出 1。`go test ./...` 的 `TestHistoryOrdered` 另覆盖正确、逆序、重复和缺项；MCP 包仍无测试文件。

快照的历史内容、模式及中文 PNG 回退渲染仍须分别整改，不能据此将 A2.4 和 A2.5 整体判为通过。
