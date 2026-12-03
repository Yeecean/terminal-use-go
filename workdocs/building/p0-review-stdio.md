# P0 复审整改：stdio PNG 完整解码

- 类型：Building
- 依据：`workdocs/plans/p0-windows-review-fixes.md` 第 6 节。
- 环境：Windows amd64，Go 1.27.3。

两个探针从当前工作目录读取或写入探针文件；备用屏幕脚本也写入该目录，并为 PowerShell 路径加引号。stdio 客户端对真正收到的 ImageContent 使用 `png.Decode`，检查 MIME 和尺寸，工具报错时返回非零。服务端在文件不存在时明确报错。

在临时运行目录构建 `mcpsmoke.exe`，使用此前探针生成的截图，走真实 CommandTransport 子进程，结果如下：

| 输入 | 实际结果 |
| --- | --- |
| 完整 PNG，56583 字节 | stdio 图像完整解码，1700×660，进程退出 0 |
| PNG 不存在 | stdio 工具报缺文件，进程退出 1 |
| 同一 PNG 截断为 28292 字节 | 客户端完整解码报 `not enough pixel data`，进程退出 1 |

运行 `go test ./...` 与 `go vet ./...` 通过；`go test` 当前仅编译两个包，均无测试文件。正例使用已有截图，尚未证明本轮截图生成与同一临时目录的端到端串联；该验证留待屏幕和字体检查整改完成后执行。
