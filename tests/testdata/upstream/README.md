# 上游兼容性基准

本目录保存原版 terminal-use 在固定提交下的真实响应及源码导出的色板，供 Go 版逐项对照。基准不是文档推断。

## 来源

| 项 | 值 |
| --- | --- |
| 仓库 | https://github.com/computer-agent-labs/terminal-use |
| 标签 | `v0.2.1`（轻量标签，无 GitHub Release） |
| 提交 | `df3a3d4531dbb63ece50ce534a5044bcca017c68` |
| package.json 版本 | `0.2.1` |
| 许可证 | MIT，`LICENSE`，Copyright (c) 2026 Computer Agent Labs, Inc. |
| 运行时 | Node.js >= 22.12.0，采集时 24.16.0 |
| 采集平台 | Windows 11 26200，AMD64 |
| 采集日期 | 2026-12-02 |

## 文件

| 文件 | 内容 |
| --- | --- |
| `v0.2.1/tools-list.json` | 一次 `initialize` 加一次 `tools/list` 的完整响应：`instructions`、`capabilities`、13 个工具的 `inputSchema` 与 `annotations` |
| `v0.2.1/probe-windows.json` | 15 步基础调用序列：创建、输入、等待、读取、截图、命令会话、重置、错误、销毁 |
| `v0.2.1/probe-interactive.json` | 28 步交互序列：按键、粘贴、点击、滚动、Resize、批处理、历史分页、备用屏幕、宽字符、软重置 |
| `v0.2.1/probe-attach.json` | Attach 协议帧与 MCP 响应：初始回放、Resize、双向数据、Detach |
| `v0.2.1/probe-caps.json` | 会话上限行为：51 次创建后的活跃数、墓碑数量、被淘汰会话的响应 |
| `v0.2.1/themes.json` | 从该提交 `src/emulator/palette.ts` 的 `THEMES` 实际导出的四套色板；不是 MCP 响应 |

## 重放方法

在仓库外取得该提交的源码并构建参考实现：

```text
corepack yarn@1.22.22 install --frozen-lockfile
corepack yarn@1.22.22 build
```

采集（`--cwd` 指向参考实现目录，`--` 之后是启动命令）：

```text
node tests/tools/export-tools-list.mjs   --out <out> --cwd <upstream-dir> -- node bin/terminal-use.js
node tests/tools/probe-reference.mjs     --out <out> --cwd <upstream-dir> -- node bin/terminal-use.js
node tests/tools/probe-interactive.mjs   --out <out> --cwd <upstream-dir> -- node bin/terminal-use.js
node tests/tools/probe-attach.mjs        --out <out> --cwd <upstream-dir> -- node bin/terminal-use.js
node tests/tools/probe-caps.mjs          --out <out> --cwd <upstream-dir> -- node bin/terminal-use.js
```

Go 版实现后，把启动命令换成 `terminal-use` 二进制即可用同一套脚本采集对照数据。

采集脚本创建的会话统一使用中性工作目录（Windows `C:\p0probe`，Unix `/tmp/p0probe`），避免提示符里出现与实现无关的绝对路径。

## 对照规则

比对前只归一化下列动态字段，其余差异都是兼容性问题：

- `sessionId` 分配值、`pid`、`cwd` 绝对路径、时间戳（`at`、`expiresAt`、`capturedAt`）、`durationMs`。
- `terminal_screenshot` 的 base64 内容与字节数；只断言 `mimeType`、PNG 可解码和画面语义。
- Attach 套接字名中的服务进程号、`node <upstream-dir>/bin/...` 形式的自带路径提示。
- 目录路径已替换为 `<upstream-dir>`、`<home>`、`<tmp>`、`<user-home>`。

## 已知非确定性

以下项目在两次相同运行之间会变化，不作为对照断言：

- `terminal_destroy` 对已退出的命令会话措辞不同（`was pid N` 或 `was already tombstoned`）。
- 向已退出的命令会话调用 `terminal_type` 时，可能返回成功也可能返回错误，取决于退出事件与调用的先后。
- `terminal_list` 的 `idle=Ns` 与各处耗时统计。
- `terminal_create` 的耗时（Windows 上 PowerShell 约 0.3–2.3 秒，cmd 约 0.3 秒）。
- 会话上限场景中被淘汰的具体 id：取决于创建顺序与访问顺序，稳定的是“活跃数等于上限、最久未用者被淘汰”。

## 采集前提

- Windows 默认控制台代码页为 936 时，`cmd /c type <UTF-8 文件>` 会把非 ASCII 字符转错；采集宽字符样本时改用 `Get-Content -Encoding UTF8`。
- 会话上限样本需要创建 51 个 `cmd.exe` 会话，本机约 16 秒。
