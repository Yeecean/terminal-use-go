# 原生 Linux 真实进程端到端审计

- 类型：Audit
- 日期：2026-12-19
- 分支：`feat/linux-support`
- 范围：原生 `linux/amd64` 无 CGO 二进制的 stdio MCP、HTTP MCP、真实 PTY、Unix Socket Attach、信号退出、命令会话和全屏 TUI
- 可复现脚本：[tests/linux/linux-e2e-smoke.py](../../tests/linux/linux-e2e-smoke.py)

## 环境

| 项目 | 实际值 |
|---|---|
| 发行版 | Ubuntu 26.04.1 LTS |
| 内核与架构 | Linux 7.0.0-48-generic，`x86_64` |
| Go | `go version go1.27.3 linux/amd64` |
| Python | `Python 3.14.4`，脚本仅使用标准库 |
| Shell | `/usr/bin/bash`、`/usr/bin/sh` |
| 中文字体探测 | `fc-match 'Noto Sans CJK SC'` 返回 Noto Sans CJK SC Regular |
| 候选二进制 | `/tmp/terminal-use-linux-candidate`，SHA-256 `45efcd14510e791c38affd25956f21ae67302313e5ee246d10b1dd10333065ca` |
| 测试脚本 | SHA-256 `b987df54b17cd71463708fd4530bb9c70a3a383087175742affcb1127932dc8e` |

候选二进制在当次工作树上以 `CGO_ENABLED=0` 构建。脚本运行前会把二进制和 `skills/` 复制到含空格与单引号的临时路径，再从无关工作目录启动，原仓库路径与二进制不被测试修改。

## 执行命令与结果

```bash
python3 -m py_compile tests/linux/linux-e2e-smoke.py
CGO_ENABLED=0 go build -o /tmp/terminal-use-linux-candidate ./cmd/terminal-use
tests/linux/linux-e2e-smoke.py \
  --binary /tmp/terminal-use-linux-candidate \
  --repo /home/yeecean/my-github/terminal-use-go \
  --report /tmp/linux-e2e-report.json
```

| 命令 | 结果 |
|---|---|
| 脚本语法编译 | 退出码 0 |
| 原生 Linux 无 CGO 构建 | 退出码 0，生成 17 MiB 候选二进制 |
| 完整端到端脚本 | 退出码 0，5 个分组全部通过，共 104 项检查，报告耗时 9.251 秒 |
| 报告令牌泄漏扫描 | 未在 `/tmp/linux-e2e-report.json` 中发现测试进程生成的临时令牌 |

初次复测期间曾出现两个与产品实现有关的问题，均已由对应实现负责人修复后重编复测。

- 早期不完全源码构建报 `internal/terminal/terminal.go:213:69: t.ptyErr undefined`。相关字段落盘后构建通过。
- 首次完整冒烟中，Attach 修改真实控制终端窗口尺寸并发送 `SIGWINCH` 后，会话仍保持旧尺寸。原因是 `internal/attach/client.go` 的 `SIGWINCH` 空分支没有到达尺寸读取和 `Resize` 帧发送逻辑。修复后同一项通过。

## 分组结果

| 分组 | 结果 | 检查数 | 主要证据 |
|---|---|---:|---|
| `cli-skills` | PASS | 6 | `--version` 成功，`skills-dir` 从无关 cwd 正确定位含空格/单引号路径旁的 `skills`，缺少 `SKILL.md` 时非零退出且 stdout 为空 |
| `shell-selection` | PASS | 5 | 未指定 `--shell` 时采用 `$SHELL=/usr/bin/sh`，缺失 `SHELL` 时回退到 `/bin/bash`，POSIX 命令与销毁成功 |
| `stdio-core` | PASS | 42 | 初始化、13 工具 schema/annotations 对上游 v0.2.1 精确一致、Shell/Command 生命周期、全部工具主路径、真实 PTY 尺寸与截图 |
| `attach-tui` | PASS | 29 | POSIX Attach 提示、UDS 权限、真实 PTY 回放/双向输入/Resize/`SIGWINCH`/`Ctrl+]`/raw 恢复/重连/清理、全屏 TUI |
| `http-security` | PASS | 22 | 令牌启动门禁、401/403 拒绝、MCP 会话解耦、子进程无令牌、可信 Host/Origin、`SIGTERM` 清理 |

## 已验证行为

### CLI、Shell 与会话

- `--version` 正常退出并输出非空版本。
- `skills-dir` 在可执行文件位于含空格和单引号的目录时仍返回正确绝对路径，并验证附带 `SKILL.md`。
- 删除临时副本中的 `SKILL.md` 后，`skills-dir` 返回非零且 stdout 为空，原仓库文件不受影响。
- Linux 默认从 `$SHELL` 选择 shell，缺失时回退 `/bin/bash` 或 `/bin/sh`。
- 显式 `--shell`、`--cwd`、`--cols`、`--rows`、`--login` 被会话继承。登录会话加载测试 `HOME` 下的 profile，并在指定 cwd 启动。
- 交互式 Shell 跨调用保留变量，UTF-8/CJK 文本可输入、匹配和读取。
- `terminal_press` 可提交已输入命令。`terminal_wait` 覆盖 pattern 匹配、超时和 quiet。
- `terminal_resize` 同时更新 VT 状态与内核 PTY，会话内 `stty size` 返回新尺寸 `27 109`。
- `terminal_batch` 顺序执行 `type` 与 `wait`，返回完整完成计数。
- `terminal_reset` 的软重置清屏但保留 shell 进程与变量，硬重置可重新运行命令会话。
- 命令会话返回真实退出码 7，保留标准输出、标准错误与最终屏幕。退出后输入被明确拒绝，硬重置后再次运行并保留退出状态。
- 未知会话返回可读的 `Unknown sessionId` 错误，销毁后会话从 `terminal_list` 消失。

### 截图与输入

- 内联 `terminal_screenshot` 返回 `image/png` 与可解码 PNG，并报告当前终端状态和尺寸。
- 指定含空格与单引号的 `filePath` 时成功写出有效 PNG，不重复返回内联图片。
- `terminal_click` 的预览模式返回可解码 PNG 且不向普通 shell 发送鼠标事件。
- 普通 shell 上的 `terminal_scroll` 返回可理解的错误。

### Attach、信号与 TUI

- 创建结果中的人类 Attach 提示可被 POSIX `shlex` 解析为可执行命令，含空格及单引号的可执行文件路径保持完整，不含 PowerShell、CMD 或 Windows 管道语法。
- Unix Socket 是当前 UID 所有的套接字，socket 模式 `0600`，父目录模式 `0700`。
- 真实控制终端中的 Attach 客户端进入 raw mode，回放当前屏幕，`--resize` 将新会话设为 `91x27`。
- 修改 Attach PTY 尺寸并触发 `SIGWINCH` 后，会话更新为 `97x29`。
- Attach 端输入经实时 PTY 到达 shell 并同步到 MCP 读取。
- 发送 `Ctrl+]` 后 Attach 进程以 0 退出，termios 的 canonical、echo、signal 与 extended-input 标志恢复，socket 保持供重连。
- 再次 Attach 会回放更新后的屏幕，不带 `--resize` 时不覆盖会话尺寸，并可再次输入和干净脱离。
- 销毁会话后 Unix Socket 被清理。
- 脚本在真实 PTY 中启动标准库实现的全屏 TUI。TUI 进入 alternate screen，验证字符输入、方向键、真实鼠标点击、滚轮、`terminal_batch`、截图和退出码 0。硬重置可重新运行 TUI。

### stdio、HTTP 与令牌隔离

- stdio 与 HTTP 的 `tools/list` 均暴露且仅暴露上游 v0.2.1 的 13 个工具。stdio 测试逐项比较全部 `inputSchema` 与 `annotations`。
- HTTP 未设置令牌或仅设置空白令牌时拒绝启动，并在 stderr 指明 `TERMINAL_USE_HTTP_TOKEN`。
- 缺失或错误 Bearer 令牌返回 401，不可信 `Host` 或 `Origin` 返回 403，显式信任的 `Host` 与 `Origin` 可成功调用工具。
- 新 MCP HTTP 会话重新初始化后仍可访问原服务器进程中的终端会话。
- stdio 与 HTTP 服务派生的 shell 进程 `/proc/<pid>/environ` 均不含 `TERMINAL_USE_HTTP_TOKEN`，shell 内展开该变量得到 `unset`。
- HTTP 服务收到 `SIGTERM` 后以 0 退出，派生 shell、长命令进程和对应 Unix Socket 均被清理。
- 服务 stdout 与 stderr 未包含测试随机生成的 Bearer 令牌。

## 未覆盖与限制

- 本记录仅证明当前 Ubuntu 26.04.1 LTS `linux/amd64` 环境。其他发行版、内核、容器权限模型和文件系统未验证。
- 中文字体回退使用本机已存在的 Noto Sans CJK。脚本在当前环境生成含 CJK 屏幕的有效 PNG，但未移除系统字体来验证“完全没有 CJK 字体”时的截图降级路径。
- Attach 权限测试验证了当前 UID、`0700` 目录和 `0600` socket。未创建第二个系统账号验证跨 UID 拒绝连接。
- 未覆盖 `SIGKILL` 强杀后的个人目录 stale socket 恢复、HTTP 4 MiB 请求体上限、32 并发请求上限、慢 Attach 客户端队列及多订阅者压力。
- 本脚本不执行 Go 单元测试、race detector 或 Windows 交叉构建。上述项目属于其他验证记录。
- 未在 Windows 真机、WSL 或远程 SSH 宿主机运行端到端测试。
