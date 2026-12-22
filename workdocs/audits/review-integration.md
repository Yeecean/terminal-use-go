# Linux 移植四组修改最终集成复验

- 类型：Audit
- 日期：2026-12-19
- 代码头：`c10d51330ce5f7be4be2293928f11e181c81dc93` 加四组修改合并后的未提交工作树
- 环境：Linux `x86_64`，Go 1.27.3（`go version go1.27.3 linux/amd64`）
- 结论：全部指定验证通过，无失败项。

## 最新复核（源码哈希 `3f4e2c22…`）

代码头 `5a1c73a12bea44b37d9fefd836a4eaca65941563` 加合并工作树。先用独立命令确认源码含测试聚合哈希为 `3f4e2c22ae795e676321ff5758ba62fa7a443d3d964675c399d8743cd2814524`，随后用一条 `set -euo pipefail` shell 命令依次串联完整矩阵，并在命令末尾再次计算相同哈希，前后都是 `3f4e2c22ae795e676321ff5758ba62fa7a443d3d964675c399d8743cd2814524`。

本轮命令与实际结果：

| 命令 | 实际结果 |
| --- | --- |
| `go test -race -count=1 -timeout=120s ./...` | 退出 0；`cmd/terminal-use` 8.017s、`internal/attach` 3.473s、`internal/mcp` 2.159s、`internal/session` 2.623s、`internal/terminal` 5.788s。 |
| `go vet ./...` | 退出 0。 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-final-OW8DzA/terminal-use ./cmd/terminal-use` | 退出 0。 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o /tmp/terminal-use-final-OW8DzA/terminal-use.exe ./cmd/terminal-use` | 退出 0。 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` | 退出 0。 |
| 对 `cmd/terminal-use`、`internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal` 逐包执行 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o <临时路径> <包>` | 5/5 包退出 0。 |
| `python3 tests/linux/linux-e2e-smoke.py --binary /tmp/terminal-use-final-OW8DzA/terminal-use --repo "$PWD" --report /tmp/terminal-use-final-OW8DzA/linux-e2e-report.json` | 退出 0；5 组通过、0 失败、耗时 8.503s；报告记录 Linux `x86_64`、uid 1000。 |

最新一轮同样仅完成 Windows 交叉构建与测试编译，未在 Windows 真机执行；端到端报告位于临时路径 `/tmp/terminal-use-final-OW8DzA/linux-e2e-report.json`，未提交。以下保留此前 `ef255d7f…` 复核及更早作废运行的历史说明。

## 源码一致性

验证前后均执行：

```sh
find cmd internal -name '*.go' | LC_ALL=C sort | xargs sha256sum | sha256sum
```

稳定重验的源码含测试聚合哈希：

| 时点 | SHA-256 |
| --- | --- |
| 重验前 | `ef255d7f1c78edac35951debd2944ca59cab10005c4a389c8558a36bb2b4a7db` |
| 重验后 | `ef255d7f1c78edac35951debd2944ca59cab10005c4a389c8558a36bb2b4a7db` |

首次执行期间其他代理更新了源码，前后哈希分别为 `2f1d2d0a0fdb395ea29528dd6b9e2191ace5ecf54f0e6409fee194a93fb733b6` 与 `ef255d7f1c78edac35951debd2944ca59cab10005c4a389c8558a36bb2b4a7db`，该次结果作废。下表全部命令均针对上述稳定哈希重新完整执行。

## 验证命令与结果

| 命令 | 实际结果 |
| --- | --- |
| `go test -race -count=1 -timeout=120s ./...` | 退出 0；`cmd/terminal-use` 7.251s、`internal/attach` 2.924s、`internal/mcp` 1.757s、`internal/session` 1.757s、`internal/terminal` 5.306s。 |
| `go vet ./...` | 退出 0。 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-recheck-iUfbUX/terminal-use ./cmd/terminal-use` | 退出 0，生成 17M 临时二进制。 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o /tmp/terminal-use-recheck-iUfbUX/terminal-use.exe ./cmd/terminal-use` | 退出 0，生成 17M Windows 交叉二进制。 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` | 退出 0。 |
| 对 `cmd/terminal-use`、`internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal` 逐包执行 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go test -c -o <临时路径> <包>` | 5/5 包退出 0；`internal/terminal` 测试二进制 9.4M。 |
| `python3 tests/linux/linux-e2e-smoke.py --binary /tmp/terminal-use-recheck-iUfbUX/terminal-use --repo "$PWD" --report /tmp/terminal-use-recheck-iUfbUX/linux-e2e-report.json` | 退出 0；5 组通过、0 失败、耗时 9.273s；报告记录 Linux `x86_64`、uid 1000。 |

端到端冒烟通过的五组为 `cli-skills`、`shell-selection`、`stdio-core`、`attach-tui`、`http-security`。覆盖内容包含工具契约、Linux Shell 选择、命令与交互会话、UTF-8/CJK、键鼠与 TUI、真实 PTY/Attach/Raw Mode/SIGWINCH、HTTP Bearer/Host/Origin 拒绝、令牌隔离与 SIGTERM 清理。

## 边界与未覆盖

- 本次只验证当前 Linux `x86_64` 宿主；Windows 二进制和测试仅完成无 CGO 交叉编译，未在 Windows 真机运行 ConPTY、PowerShell/CMD、WSL、SSH、Named Pipe ACL 或控制台恢复。
- `tests/p0probe` 是独立模块，不属于根模块 `./...` 的测试集合，本次未执行。
- 端到端冒烟报告位于临时路径 `/tmp/terminal-use-recheck-iUfbUX/linux-e2e-report.json`，未提交到仓库；关键统计已记录于本文。
- 本审计锚定上述源码聚合哈希与 `c10d513` 加合并工作树；若之后源码或测试再次变更，应重新执行本矩阵，旧结果不能代表新工作树。
