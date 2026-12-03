# P1 分页 PNG 截图与点击位置预览

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 2、3 节。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3；根模块引入 P0 已验证的 `tuios.dev/shot v0.2.1`。

`Terminal.ScreenshotPNG` 在 VT 锁内复制当前视口或屏幕高度的历史页，锁外按 `dark`、`light`、`solarized-dark`、`solarized-light` 的上游色板解析单元格、光标并渲染 PNG。未知主题与非法页码返回错误。点击预览在当前页叠加可见洋红色位置标记，不发送输入。画面最多 200000 单元格用于截图，超过返回错误，以限制 PNG 和单元格分配；这是需要后续评估的额外兼容限制，终端创建及文字读取不受此截图限制。

截图使用系统 `msyh.ttc` 作为 CJK 回退，同一网格和字体 Frame 用于缺字检查及渲染；缺失字形通过 `MissingGlyphs` 返回。系统字体不随程序分发。实机通过 PowerShell/ConPTY 输出中文和红色文字，检查网格文字与颜色、回退缺字、完整 `png.Decode`、PNG 中红色像素及预览洋红色标记。临时 overlay 去掉回退字体时，同一测试报告缺 `中`、`文`，退出 1。额外测试历史页不同、页码钳制、主题背景、越界预览及历史页不绘制窗外光标。

`CGO_ENABLED=0` 相关测试双轮和 `go vet ./...` 通过；`CGO_ENABLED=1` 截图与交互 race 测试通过。当前 PNG 使用 shot 默认 Go Mono 和系统回退，字形尺寸不保证与上游 JetBrains Mono 像素一致；所有色板的逐色比较、高亮范围及真实 TUI 截图仍待补充。截图渲染库和上游色板的分发声明需纳入产品最终许可证清单。
