# P0 探针整改：数据竞争与断言

- 类型：Building
- 日期：2026-12-02
- 依据：[Windows P0 整改开发指令](../plans/p0-windows-remediation.md)、[近期 P0 工作复审](../audits/p0-recent-work-review.md)

## 结论

A1 数据竞争已关闭：VT 的写入、Resize、屏幕读取、截图与快照现在共用一把锁，竞态构建连续两次运行均为 exit 0、无竞态报告。A2 中除终端应答的 DA1 一项外，其余断言都改为只能由程序输出产生的证据并通过。Windows → WSL 已在 Go 探针中实测通过；授权 SSH 因没有可用主机标记 `BLOCKED`。

## 环境

| 项 | 值 |
| --- | --- |
| 主机 | Windows 11 26200，AMD64 |
| Go | go1.27.3 windows/amd64 |
| 工作目录 | `C:\p0probe` |
| 终端尺寸 | 100×20 |
| 依赖 | xpty v0.1.4、tuios.dev/vt v0.3.3、tuios.dev/shot v0.2.1、MCP Go SDK v1.9.0 |

## A1：同步边界

`tests/p0probe/term.go` 引入 `term`：一个 PTY 加一个 VT，所有 VT 访问都在 `mu` 之下。

- 输出 goroutine 读 PTY 后在锁内 `emu.Write`，并在**同一把锁内**用 `emu.TakeResponses` 取走终端应答，释放锁后才写回 PTY。
- 屏幕行、光标、模式、滚动历史、单元格宽度、软换行标志、截图网格、快照捕获全部走同一个加锁读取方法。
- 截图先用 `shot.FromScreen` 在锁内复制出独立 `Grid`，PNG 渲染在锁外进行；快照 `snapshot.Capture` 同样在锁内完成复制。
- 阻塞 I/O（PTY 读写、进程等待、轮询）都不在锁内。
- 写入 PTY 由单独的 `wmu` 串行化，终端应答与按键输入不会互相插入。

验证：

```text
cd tests/p0probe
go build -race -o p0probe-race.exe .
.\p0probe-race.exe
```

结果：两次运行均无 `WARNING: DATA RACE`，全部检查通过，退出码 0（第二次 16.0 秒）。

## A2：断言证据

| 检查 | 通过条件 | 实测结果 |
| --- | --- | --- |
| `shell-powershell` | 屏幕上出现只由执行产生的 `p0-host-42` | PASS，输入的是 `('p0-host-' + (6*7))` |
| `shell-cmd` | 出现 `out-42` | PASS；cmd 按行展开 `%x%`，所以 `set` 与 `echo` 必须分两次输入 |
| `resize-child-report` | 子进程自己报告 `W100`、`H20`，同时 VT 尺寸为 100×20 | PASS，子进程读的是 `[Console]::WindowWidth/Height` |
| `altscreen-program` | 主屏标记保留、进入备用屏幕、收到按键、退出后主屏恢复 | PASS，`x` 被程序读到并回显为 `ALT-P0-DONE-x` |
| `terminal-answer` | PTY 子程序发出 `ESC[6n` 并**收到**回包 | PASS，回包 `ESC[2;1R`（十六进制 `1b5b323b3152`） |
| `cjk-width` | `中` 的单元格宽度为 2 | PASS |
| `colour-cells` | 输出行的单元格前景色不同于默认色 | PASS，标记用 `('COLOR-' + (6*7))` 避免撞上命令回显 |
| `soft-wrap` | 150 字符行在 100 列下产生软换行标志 | PASS，`RowSoftWrapped` 为真 |
| `scrollback-order` | 历史非空且 `SB-01` 早于 `SB-40` | PASS，29 行历史 |
| `screenshot-png` | PNG 可解码且大于 1KB | PASS，56583 字节 |
| `font-default-misses-cjk` | 默认 Go Mono 缺 CJK 字形 | PASS，缺 `中文` 两字 |
| `font-cjk-fallback` | 加入 `msyh.ttc` 回退后无缺字 | PASS，缺 0 字 |
| `snapshot-replay` | 可见单元格、光标、历史长度、ANSI 模式全部一致 | PASS，1013 字节回放，光标 `(15,19)`，历史 14 行 |
| `command-exit` | 命令会话输出标记后以退出码 3 结束 | PASS |
| `release-on-close` | 关闭后读 goroutine 返回、子进程退出、句柄不累积 | PASS，关闭后 2–6ms 返回，goroutine 1→1，句柄 164→174（三轮） |
| `wsl-nested` | 会话内进入 WSL 执行命令并返回 Windows Shell | PASS，`p0-wsl-42`、`Linux`、`after-wsl-4` |
| `ssh-nested` | 会话内用 `ssh.exe` 连授权主机 | `BLOCKED`，未提供 `P0_SSH_HOST`/`P0_SSH_USER`/`P0_SSH_KEY` |

### DA1 被 ConPTY 截获

`terminal-answer-da1` 标记 `BLOCKED`。子程序发 `ESC[c` 收到的回包是 `ESC[?61;6;7;21;22;23;24;28;32;42c`，而把同一查询喂给本地 VT 得到的是 `ESC[?62;22c`。两者不同，说明 DA1 在 ConPTY 层就被应答了，VT 根本没有看到这条查询。

结论：ConPTY 只透传一部分查询。CPR（`ESC[6n`）可完整走通“子程序 → PTY → VT → PTY → 子程序”链路，DA1 不能作为该链路的证据。P1 实现终端应答时应以 CPR、以及后续实测确认可透传的查询作为验收项。

## A4：WSL 与 SSH

- WSL：探针创建的 PowerShell 会话内执行 `wsl.exe -e bash -lc 'uname -s; echo p0-wsl-$((6*7))'`，同屏出现 `Linux` 与 `p0-wsl-42`，随后本地命令 `after-wsl-4` 正常执行，证明原 Windows 会话未受影响。
- 注意：bash 命令必须用单引号包裹，否则 PowerShell 会先展开 `$(...)`。
- SSH：`ssh.exe` 存在，但没有授权的测试主机与密钥，按指令标记 `BLOCKED`，不伪造结果。补齐条件为设置 `P0_SSH_HOST`、`P0_SSH_USER`、`P0_SSH_KEY` 后重跑 `.\p0probe.exe`。

## 复现

```text
cd tests/p0probe
go build -o p0probe.exe .
.\p0probe.exe              # 普通运行，退出码 0 表示全部通过
go build -race -o p0probe-race.exe .
.\p0probe-race.exe         # 竞态运行
```

`BLOCKED` 不计入失败，退出码仍为 0，需要人工确认清单里的 `BLOCKED` 项。

## 遗留

- SSH 场景等待授权主机。
- 真实 TUI（vim、top 等）仍用 PowerShell 脚本模拟备用屏幕；P2 验收 Attach 时再补真实程序。
- `attached` 帧协议、多客户端与空闲回收不在本阶段。
