# 共享交互终端列表重连提示（Building B）

- 类型：Building
- 日期：2026-12-19
- 规划：[共享交互终端保活](../plans/shared-keepalive.md)
- 范围：`internal/attach/server.go`、`internal/mcp`、`README.md`、本文档

## 变更

### 精确查询实际监听路径

- `attach.pipeServer` 记录 `Hub.Start` 创建监听器时使用的路径。`Hub.Start` 对已存在端点返回同一 `server.path`。
- 新增 `Hub.Path(id int) (string, bool)`，通过 `Hub.mu` 只读锁查询现有 `pipeServer.path`。该接口不启动、探测或清理端点，未注册时直接返回 `false`。
- 端点停止后由原有 `pipeServer.run` 的退出清理从 `Hub.servers` 删除，不引入第二份 MCP 侧缓存，因此 tombstone 过期后 `Hub.Path` 自然失效且不会泄漏。
- `Hub.mu` 改为 `sync.RWMutex`，其余修改路径保持写锁语义；`Start`、`Remove`、`Close` 与查询互斥。

### terminal_list 附加本机 attach 命令

- `terminal_list` 直接以 `renderSessionList(s.sessions.List(), s.sessions.Tombstones(), executablePath(), s.attach.Path)` 渲染，不在列表前预判或遍历端点，避免并发 `Start` 后生成空的可执行路径。
- 每个存活交互会话（非 `command` 且未 `Exited`）在描述行下方输出：
  `    attach for the human user (<shell>): <attach command>`
- 描述行保留会话数字 ID 与可选 `label`。标签仅用于辨认且允许重复，attach 命令始终绑定数字会话 ID 和 `Hub.Path` 返回的实际监听路径。
- 一次性 `command` 会话、墓碑和没有活动监听器的会话不输出 attach 命令。
- 复用 `attach_notice_unix.go` / `attach_notice_windows.go` 的平台引用逻辑：POSIX 使用单引号闭合与 `'\''` 转义，Windows PowerShell 使用 `&` 调用与单引号双写。`terminal_create` 和 `terminal_list` 共用 `executablePath()` 与 `attachCommand`。
- `internal/mcp/tools.json` 未修改，13 个工具的名称、输入 Schema、annotations 与默认值保持不变。

### 标签、重连与清理说明

- `README.md` 说明 `--keep-alive` 默认行为、`terminal_list` 中的标签与命令格式、脱离后重复运行同一命令的重连方式，以及显式退出、`terminal_destroy` 和服务关闭的清理边界。
- attach 提示改称平台中立的 attach endpoint；Linux 仍是 Unix Domain Socket，Windows 仍是 Named Pipe。
- `terminal_list` 保持只读；它不会为了显示命令而创建缺失监听器或扫描/清理外部 socket。

### 测试

- 新增 `internal/mcp/list_test.go`，覆盖标签、存活交互会话命令、`command` 会话/墓碑/缺失端点不输出命令，以及平台引用函数生成的精确命令文本。
- 为 `attach_notice_unix_test.go` 增加 `//go:build !windows`，为 `attach_notice_windows_test.go` 增加 `//go:build windows`，避免 POSIX 测试被编入 Windows 测试二进制。
- 新增 `internal/mcp/list_linux_test.go`：
  - 直接由 Manager 创建但未启动 Hub 的会话，调用 `terminal_list` 后仍无 socket、无 `Hub.Path`，验证列表无副作用。
  - 通过 MCP 创建的交互会话，`Hub.Path` 与 `attach.FindPipes` 返回的实际监听 socket 完全一致；从列表提取的 POSIX 命令通过 `sh -n -c` 语法检查，创建设置与重复列表输出一致；销毁后命令和端点均消失。
  - 会话退出进入墓碑时端点仍保留；tombstone 过期并被 `Sweep` 清除后，`Hub.Path` 自动变为不可用。

## 验证

环境：Linux `amd64`，Go `1.27.3`，`CGO_ENABLED=1` 用于 race，临时产物写入 `/tmp`。

| 命令 | 结果 |
| --- | --- |
| `gofmt -d internal/attach/server.go internal/mcp/server.go internal/mcp/attach_notice.go internal/mcp/list_test.go internal/mcp/list_linux_test.go internal/mcp/attach_notice_unix_test.go internal/mcp/attach_notice_windows_test.go` | 无输出 |
| `go test ./internal/attach ./internal/mcp -count=1` | 通过 |
| `go test ./internal/mcp -count=1` | 通过（含 tombstone 过期后的 `Hub.Path` 清理用例） |
| `go test -race ./... -count=1` | 全部通过：`cmd/terminal-use` 7.297s、`internal/attach` 2.923s、`internal/mcp` 3.478s、`internal/session` 4.020s、`internal/terminal` 5.040s |
| `go vet ./...` | 通过 |
| `GOOS=windows GOARCH=amd64 go list -f '{{.TestGoFiles}}' ./internal/mcp` | 仅包含 Windows/通用测试，未包含 Unix/Linux 专用测试 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o /tmp/terminal-use-building-b-mcp-windows.test.exe ./internal/mcp` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./internal/attach ./internal/mcp` | 通过 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-building-b-windows.exe ./cmd/terminal-use` | 通过 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-building-b ./cmd/terminal-use` | 通过 |
| `python3 tests/linux/shared-smoke.py --binary /tmp/terminal-use-building-b --repo /home/yeecean/my-github/terminal-use-go --report /tmp/building-b-shared-smoke.json` | 通过，stdio 与 HTTP 两组全部通过（2 passed, 0 failed）；脚本从列表提取真实 attach 命令，在含空格与单引号的二进制/运行时路径下连接、脱离、重连并验证清理 |
| `git diff --exit-code -- internal/mcp/tools.json` | 通过（工具 schema 文件未改动） |

## 未覆盖

- Windows 真机运行测试未执行；Windows 侧仅完成交叉 vet、测试二进制编译和无 CGO 构建。PowerShell 命令格式由平台测试源码与交叉编译覆盖，但没有在本机实际运行。
- 本记录不重复 Building A 的小容量/模拟时钟单元测试或 Audit 的完整验收；相关结果分别见对应工作记录与验收报告。
