# P0 复审整改：中文 PNG 与字体回退

- 类型：Building；依据：`workdocs/plans/p0-windows-review-fixes.md` 第 4.4、6 节。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3、`CGO_ENABLED=0`。

在中文、彩色内容仍可见时复制同一屏幕网格；确认网格包含 `中文` 和红色 `COLOR-42`。用这一网格和包含 Windows 微软雅黑回退字体的同一 Frame 执行 `shot.MissingGlyphs` 与 `shot.RenderPNG`，检查错误、缺字、完整解码与写入结果。找不到字体时该项标记 BLOCKED。

在新建临时运行目录的 Windows 实测中，默认字体缺 `中文`，回退字体缺字为空；生成并完整解码 115102 字节 PNG，随后同目录的 MCP stdio 子进程成功传输和解码该图像，两个程序均退出 0。临时 overlay 移除回退字体后，同一字形检查报告缺 `中文`、截图检查失败，探针退出 1。

`go test ./...` 中历史顺序测试通过；MCP 包无测试文件。字体资产及再分发条件见 `workdocs/building/p0-review-licenses.md`。
