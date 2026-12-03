# stdio 传输、构建与许可核对

- 类型：Building
- 日期：2026-12-02
- 依据：[Windows P0 整改开发指令](../plans/p0-windows-remediation.md) 第 4 节

## 结论

MCP Go SDK 的真实 stdio 链路已通过子进程验证：初始化、`tools/list`、文本与 PNG 图像调用全部成功，子进程在客户端关闭后以退出码 0 结束。`CGO_ENABLED=0` 下两个二进制都能构建并正常运行。随二进制链接的 22 个模块只有 MIT（18）和 BSD-3-Clause（4），没有 copyleft，也没有链接 libghostty。CJK 截图必须使用系统字体，不得随程序分发 Windows 字体。

## 环境与命令

```text
cd tests/p0probe
go version                 # go1.27.3 windows/amd64
go env GOOS GOARCH CGO_ENABLED   # windows amd64 1
go mod verify              # all modules verified
go vet ./...               # exit 0
go test ./...              # ?  p0probe [no test files] / ? p0probe/mcpsmoke [no test files]
```

`go test` 只证明两个包可以编译，没有任何测试函数；本文所称的通过均指探针程序的实际运行结果，不引用 `go test`。

## stdio 传输

`tests/p0probe/mcpsmoke/main.go` 有两种模式：

- `mcpsmoke.exe serve`：服务端，用 `mcp.StdioTransport` 接 `os.Stdin`/`os.Stdout`。`Server.Connect` 返回后服务在独立 goroutine 运行，因此 `serve` 必须 `session.Wait()` 才不会立刻退出——第一版就是漏了这一步，客户端在 `initialize` 收到 EOF。
- `mcpsmoke.exe`：客户端，用 `mcp.CommandTransport` 启动自己（`serve`），走真实进程管道。

```text
go build -o mcpsmoke.exe ./mcpsmoke
.\mcpsmoke.exe
```

| 检查 | 结果 |
| --- | --- |
| `memory-*` 5 项 | PASS，内存传输下契约一致 |
| `stdio-connect` | PASS，启动 `mcpsmoke.exe serve` |
| `stdio-tools-list` | PASS，1 个工具 |
| `stdio-call-text` | PASS，`echo:hi` |
| `stdio-call-image` | PASS，`image/png` 1700×660，56583 字节，可解码 |
| `stdio-unknown-tool` | PASS，返回错误 |
| `stdio-child-exit` | PASS，`close=<nil> code=0` |

图像内容来自探针刚生成的 `p0-screenshot.png`：文件缺失或无法解码时工具返回错误，对应检查会失败，不会静默退化成假数据。

## 无 CGO 构建

```text
$env:CGO_ENABLED = '0'
go build -o p0probe-nocgo.exe .
go build -o mcpsmoke-nocgo.exe ./mcpsmoke
.\p0probe-nocgo.exe        # exit 0，failed=false blocked=2
.\mcpsmoke-nocgo.exe       # exit 0，11 项 PASS
```

竞态构建需要 CGO，单独在 `CGO_ENABLED=1` 下构建 `p0probe-race.exe` 运行，见[探针整改记录](p0-probe-remediation.md)。

## 依赖许可

`go version -m p0probe.exe` 列出的实际链接模块（22 个）：

| 许可 | 数量 | 模块 |
| --- | --- | --- |
| MIT | 18 | charmbracelet/colorprofile、charmbracelet/ultraviolet、charmbracelet/x/{ansi,conpty,term,windows,xpty}、clipperhouse/{displaywidth,uax29}、creack/pty、lucasb-eyer/go-colorful、mattn/go-runewidth、muesli/cancelreader、rivo/uniseg、xo/terminfo、tuios.dev/{progstatus,shot,vt} |
| BSD-3-Clause | 4 | golang.org/x/{image,sync,sys,text} |

- 全部为宽松许可，允许闭源分发，条件是保留版权与许可声明。发布二进制时需附带第三方声明文件。
- `go.mitchellh.com/libghostty` 在 `go.mod` 里但**没有**进入二进制：`go list -deps` 中 libghostty 包数量为 0，因为 vt 默认用纯 Go 后端，只有 `-tags ghostty` 才切换实现。产品不使用该构建标签，避免引入 LGPL/复杂的原生依赖。
- 本仓库自身还没有 `LICENSE` 文件。这不影响探针结论，但对外发布前必须补上。

## 字体

| 项 | 结论 |
| --- | --- |
| shot 默认字体 | 内嵌 Go Mono（随 `golang.org/x/image`，BSD-3）；探针实测缺 `中`、`文` 两个字形 |
| 回退字体 | `C:\Windows\Fonts\msyh.ttc`（微软雅黑），加为 `Frame.Fallback` 后缺字数为 0 |
| 分发条件 | 微软雅黑属 Windows 系统字体，**不可**随程序分发或内嵌。程序只能在运行时读取系统字体路径 |
| 实现要求 | P1 的截图实现按「系统字体存在则作为 Fallback，不存在则退回 Go Mono 并让缺字可见」处理，并把字体路径做成可配置项 |

## 复现

```text
cd tests/p0probe
go build -o p0probe.exe . && .\p0probe.exe          # 截图由这一步生成
go build -o mcpsmoke.exe ./mcpsmoke && .\mcpsmoke.exe
```

## 遗留

- `go test` 仍无测试函数；P1 起要为终端与会话核心补真实测试，不能只依赖探针。
- 产品仓库的 `LICENSE` 与第三方声明文件待 P4 交付时补齐。
- CJK 字体回退目前只验证了微软雅黑，其它 Windows 版本的字体差异未覆盖。
