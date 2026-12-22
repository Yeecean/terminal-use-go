# 共享交互终端保活验收冒烟

- 类型：Building
- 日期：2026-12-19
- 规划：[共享交互终端保活](../plans/shared-keepalive.md)
- 范围：`tests/linux/shared-smoke.py`、`workdocs/building/shared-smoke.md`

## 变更

- 新增独立 Python 标准库冒烟脚本 `tests/linux/shared-smoke.py`。脚本复用同目录 `linux-e2e-smoke.py` 的 MCP 与真实 PTY 客户端工具，不引入外部依赖。
- 将待测二进制复制到含空格和单引号的目录，把 `XDG_RUNTIME_DIR` 指向同样含空格和单引号的私有目录，验证 `terminal_list` 输出的 POSIX attach 命令可直接按 shell 规则解析并启动。
- stdio 场景验证：
  - `--help` 显示 `keep-alive` 默认开启，`--keep-alive=false` 可正常启动，13 个工具的名称、Schema 与 annotations 未改变。
  - 同时创建两个交互会话，核对会话 ID、PID、`SHARED_SMOKE_VAR` 与工作目录彼此独立，并确认从一个会话输入不会出现在另一个会话画面。
  - 从 `terminal_list` 的对应会话段落提取 attach 命令，在真实 Linux PTY 中连接、输入、按 `Ctrl+]` 脱离、再次连接，并在脱离期间继续通过 MCP 操作。
  - 脱离和重连后核对原 PID、导出变量、工作目录与画面回放，确认会话未换进程且 attach socket 保留。
  - 显式 `exit` 不被保活拦截；`terminal_destroy` 清除进程和 socket；stdio stdin EOF 关闭服务时拆除仍在线的 attach 客户端，并清理剩余 PTY 与 socket。
- HTTP 场景验证：
  - 启动常驻 HTTP MCP 服务并建立两个相互独立的 MCP 客户端会话。
  - 客户端 A 创建两个交互会话；客户端 B 通过 `terminal_list` 获取两者的精确 attach 命令，并向会话 A 输入命令，客户端 A 可读取到同一状态。
  - 客户端 B 销毁会话 B 后，会话 A 与对应 socket 保持存活，客户端 A 的列表同步更新。
  - 真实 PTY 按列表命令连接会话 A 并回放客户端 B 产生的状态；服务收到 `SIGTERM` 后正常退出，活动 attach 客户端退出，PTY 进程与所有 socket 均清理，日志不含 HTTP 令牌。

## 验证

环境：Linux amd64，Python 3，使用当前共享工作树构建的临时二进制。

| 命令 | 结果 |
| --- | --- |
| `PATH=$HOME/.local/bin:$PATH CGO_ENABLED=0 go build -o /tmp/terminal-use-shared-smoke ./cmd/terminal-use` | 通过 |
| `PATH=$HOME/.local/bin:$PATH python3 tests/linux/shared-smoke.py --binary /tmp/terminal-use-shared-smoke --repo /home/yeecean/my-github/terminal-use-go --report /tmp/shared-smoke-report.json` | 通过，2 组通过、0 组失败 |

## 未覆盖

- 6 小时空闲回收与 50 会话容量压力需要小容量/模拟时钟测试，由 Building A 的单元测试覆盖；本冒烟脚本验证默认启动和 `--keep-alive=false` 参数解析。
- 本脚本不替代 Plan 中的 `go test -race`、`go vet`、双平台无 CGO 构建和 Windows vet，这些仍由 Audit 范围执行。
- 未在 Windows 真机运行。
