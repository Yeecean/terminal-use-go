# P0 上游锁定与兼容性基准采集

- 类型：Building
- 日期：2026-12-02
- 依据：[开发指令 P0.1/P0.2](../plans/v1-development-instructions.md)；[工程规划书](../../terminal-use-go-v1-plan.md) 第 9 节

## 结论

上游版本已锁定，参考实现已在本机构建并运行，13 个工具的 Schema 和行为基准已采集。P0.2 仍缺交互类工具、会话回收和 Attach 的实测；P0.3 的 Go 依赖与跨平台实机验证尚未开始，因此 **P0 未通过**，不能进入 P1。

## 已完成

### 版本锁定

| 项 | 值 |
| --- | --- |
| 仓库 | https://github.com/computer-agent-labs/terminal-use |
| 标签 | `v0.2.1`，轻量标签，直接指向提交 |
| 提交 | `df3a3d4531dbb63ece50ce534a5044bcca017c68` |
| 版本 | `package.json` 为 `0.2.1`，`terminal-use --version` 输出 `0.2.1` |
| 许可证 | MIT，`LICENSE`，Copyright (c) 2026 Computer Agent Labs, Inc. |
| 工具注册入口 | `src/mcp/tools/index.ts` 的 `TOOLS`，经 `src/index.ts` 的 `buildServer()` 注册 |
| 启动入口 | `bin/terminal-use.js` → `src/bin/terminal-use-main.ts`，`serveStdio` |
| 构建 | `corepack yarn@1.22.22 install --frozen-lockfile` + `build`（tsc），Node 24.16.0 |
| GitHub Release | 不存在 `v0.2.1` 的 Release；仅以标签为准 |

### 参考实现运行

在本机 Windows 上构建成功，`--version` 输出 `0.2.1`，`skills-dir` 输出包内 `skills` 目录。stdio MCP 服务以 `initialize` + `tools/list` 正常响应。

### 兼容性基准

- 13 个工具：`terminal_batch`、`terminal_click`、`terminal_create`、`terminal_destroy`、`terminal_list`、`terminal_press`、`terminal_read`、`terminal_reset`、`terminal_resize`、`terminal_screenshot`、`terminal_scroll`、`terminal_type`、`terminal_wait`，顺序按名称排序，与规划书清单一致。
- 采集脚本与样本：`tests/tools/`、`tests/testdata/upstream/`。重复执行导出脚本得到与样本逐字节相同的工具定义。
- 15 步调用序列（Windows）：创建默认 Shell、输入、等待、读取、截图、创建命令会话、读取、输入、硬重置、列表、未知会话报错、销毁、列表。13 步成功，1 步按预期返回工具错误（未知 `sessionId`）。

### 从源码核实的默认值（规划书中的候选值确认）

| 项 | 值 | 来源 |
| --- | --- | --- |
| 屏幕尺寸、历史 | 120 列 × 30 行，scrollback 5000 | `McpContext.ts` |
| 最大活跃会话 | 50，达到上限时淘汰最久未用 | `McpContext.ts` |
| 空闲回收 / 墓碑保留 / 扫描周期 | 6 小时 / 30 天 / 30 分钟 | `McpContext.ts` |
| Windows 默认 Shell | `powershell.exe -NoLogo` | `pty/spawn.ts` |
| `terminal_type` | `idleMs` 200，`maxWaitMs` 5000，硬上限 10000 | `tools/type.ts` |
| `terminal_wait` | `timeoutMs` 默认 30000、上限 600000；`until=command` 时 `quietMs` 300，`until=quiet` 时 1000；pattern 额外扫描 200 行 | `tools/wait.ts` |
| Windows 命令等待 | 无法判断前台进程时退化为 2 秒静默推测，响应中明确提示 | `tools/wait.ts`，实测输出 |
| `terminal_batch` | 每步静默 100ms、上限 2000ms；末步 200、5000 | `tools/batch.ts` |
| Attach 帧 | 1 字节类型 + 4 字节大端长度 + 载荷；DATA `0x01`、RESIZE `0x02`（`"cols,rows"`）、DETACH `0xFF` | `attach/framing.ts` |
| Attach 套接字 | Unix `<tmp>/terminal-use-<uid>/<pid>-<sessionId>.sock`；Windows 命名管道 `\\.\pipe\terminal-use-<pid>-<sessionId>` | `attach/AttachServer.ts` |
| Attach CLI | `attach <id> [--resize] [--socket=PATH]`，Detach 键 Ctrl+]（0x1d）；`--resize` 默认关闭 | `attach/client.ts` |

## 未完成

- P0.2：`terminal_press`、`terminal_scroll`、`terminal_click`、`terminal_batch`、`terminal_resize`、`terminal_screenshot` 分页、`paste`、`terminal_list` 墓碑显示、会话上限与空闲回收的实测序列。
- P0.2：Attach 的初始回放、实时输出、多客户端、慢客户端与 Raw Mode 恢复实测。
- P0.3：xpty、vt、snapshot、shot 组合验证；官方 MCP Go SDK 冒烟；`CGO_ENABLED=0` 构建；许可证与字体再分发核对。
- P0.3：Unix 实机与 WSL、SSH 验证。

## 问题与风险

- **网络**：从 GitHub 克隆大包时两次在传输中断开（`curl 56`），改用 GitHub API 解析标签、`codeload` 按 SHA 下载 tarball 取得源码。源码内容的可信度依赖 GitHub 对该 SHA 的归档，未通过本地 git 对象校验。
- **基准覆盖窄**：行为基准只有 Windows 一份，且只覆盖 15 步；Unix 行为与 Attach 协议尚无实测数据。
- **上游为轻量标签**：无 Release 记录，版本对应关系只能由标签本身和 `package.json` 确认。
- **非确定性**：命令会话退出与后续调用的先后会影响措辞（`was pid N` 与 `was already tombstoned`）和 `terminal_type` 的成败，对照时必须归一化。
