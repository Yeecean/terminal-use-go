# P3 认证后的 Streamable HTTP

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 5 节。

## 范围

新增 `internal/mcp/http_windows.go`：官方 SDK 的 Streamable HTTP handler 挂在 `/mcp`，与 stdio 复用同一进程级 Session Manager 和 13 个工具定义。启动入口为 `terminal-use.exe --transport http --listen 127.0.0.1:8765`（默认回环），认证令牌取自 `TERMINAL_USE_HTTP_TOKEN`，缺失或空白直接启动失败。授权使用 SDK 的 `auth.RequireBearerToken`，以常量时间比较单一静态令牌，并覆盖 POST、流式 GET 和 DELETE；无效凭据在工具调用前返回 401。

`Host` 只接受实际监听地址（含主机名）与 `--http-trusted-host` 追加项；`Origin` 仅接受 `--http-trusted-origin` 精确项，缺省时浏览器来源一律拒绝。SDK 自身的 loopback Host 保护会拒绝反向代理的 Host，因此显式关闭并由本层白名单替代。请求体上限 4 MiB（含 chunked），并发 POST 预算 32，超出分别返回 413 与 429。日志只写请求方法、路径、状态、耗时，以及工具名、会话 ID、结果类别和耗时，不写 Authorization、环境变量或终端正文。

停止时直接关闭 HTTP 服务而不使用会无限等待事件流的优雅关闭，然后由调用方关闭 Attach Hub 与 Session Manager，使终端和命名管道收尾。令牌变量在派生子进程前按 Windows 不区分大小写规则从继承环境中删除（`terminal.AuthTokenEnv`，`internal/terminal/config_windows.go`）。

## 验证

- `internal/mcp/http_windows_test.go`：空令牌启动失败；缺令牌、错令牌 401；非法 Host、非法 Origin 403；允许的 Host 和 Origin 可达；4 MiB 以上（定长与 chunked）413。授权客户端初始化、13 个工具、PowerShell 文本、`pattern` 等待、命令会话退出画面、PNG 图像、未知会话工具错误；关闭 MCP 连接后新连接用同一终端 ID 读回会话变量；`terminal_destroy` 收尾。
- `cmd/terminal-use/http_windows_test.go`：真实 exe 无令牌启动非零退出并输出变量名；真实 exe 上报监听地址后被真实 HTTP MCP 客户端创建、读取、销毁会话，且未认证 POST 为 401；进程内对照 `serveHTTP` 在客户端仍连接时停止，15 秒内返回，随后 Manager 无存活会话。
- `internal/terminal/config_windows_test.go`：令牌以不同大小写注入环境后，`cmd.exe` 中不可见，显式 `Env` 仍可见。
- 负例 overlay 分别移除认证中间件和 Host 白名单，同一断言报 `missing token: got 200`、`bad host: got 200` 并退出 1；移除子进程环境过滤后报令牌泄漏并退出 1。
- 手工用 `curl.exe` 对真实 exe 初始化：有令牌 200（SSE 响应与 `Mcp-Session-Id`），无令牌和错令牌均 401。

普通全量测试、`internal/mcp` 与 `cmd/terminal-use` 的 race 测试、`go vet ./...`、`go mod verify`、`go mod tidy -diff` 通过。

## 未覆盖

没有从第二台授权设备经真实 HTTPS 反向代理接入；TLS 终止、代理透传和真实网络中断仍待整体验收。静态令牌不轮换、不区分用户，权限等同运行服务的 Windows 账户。日志为 stderr 文本格式，未接入文件轮转或外部收集。
