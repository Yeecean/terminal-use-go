# Linux 首轮与复测集成验证

类型：Audit · 2026-12-19 · `feat/linux-support` · Go `1.27.3 linux/amd64`

本记录汇总 Windows 无 CGO 基线上完成平台拆分后的首轮集成验证，以及提交 `76a1729`（支持 Linux 原生 attach）后的复测。构建产物均写入 `/tmp`。两次验证都在包含其他未提交 Linux 实现改动的工作区中执行，工作区状态只用于定位代码快照。

## 首轮

- 代码状态：`15d39a8` 加 81 项未提交改动。
- 原始日志：`/tmp/terminal-use-integration-20261219T112507Z/`。

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-linux-candidate ./cmd/terminal-use` | `0` | 生成静态链接 ELF x86-64 |
| `go test -race -timeout 90s ./...` | `1` | `internal/attach`、`internal/mcp`、`internal/session`、`internal/terminal` 通过，`cmd/terminal-use` 失败 |
| `go vet ./...` | `0` | 无诊断输出 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-win.exe ./cmd/terminal-use` | `0` | 生成 PE32+ x86-64 |
| `GOOS=windows GOARCH=amd64 go vet ./...` | `0` | 无诊断输出 |

首轮唯一失败为 `TestLinuxCLIStdioAndAttach`：

```text
--- FAIL: TestLinuxCLIStdioAndAttach (3.95s)
    main_linux_test.go:358: explicit attach: err=<nil> stderr=[terminal-use] attached to session 1 via /run/user/1000/terminal-use/terminal-use-192980-1. Press Ctrl+] to detach.
FAIL
```

该次显式 attach 正常退出，但 stderr 只有附着提示，缺少测试要求的 `detached.`。首轮未报告数据竞争。

## 复测

- 代码状态：提交 `76a1729df811b984952640cd40d2032523451b52` 加 69 项未提交改动。验证前后 `git status --porcelain=v1` 完全一致，本次验证未修改仓库。
- 原始日志：`/tmp/terminal-use-integration-retest-20261219T114044Z/`。

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test -race ./...` | `0` | 全部通过，无竞态报告 |
| `go vet ./...` | `0` | 无诊断输出 |
| `CGO_ENABLED=0 go build -o /tmp/terminal-use-linux-candidate-retest ./cmd/terminal-use` | `0` | 生成静态链接 ELF x86-64，`17325868` 字节 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-win-retest.exe ./cmd/terminal-use` | `0` | 生成 PE32+ x86-64，`17703424` 字节 |
| `GOOS=windows GOARCH=amd64 go vet ./...` | `0` | 无诊断输出 |
| `go test -race -count=3 ./cmd/terminal-use -run TestLinuxCLIStdioAndAttach` | `0` | 连续 3 次通过，总耗时 `13.568s` |

`go test -race ./...` 的包结果为 `cmd/terminal-use` `7.064s`、`internal/attach` `2.729s`、`internal/mcp` `1.855s`、`internal/session` 和 `internal/terminal` 使用缓存。首轮失败的 `TestLinuxCLIStdioAndAttach` 在完整竞态测试及 3 次定向复测中均通过。

## 未覆盖项

- 未执行 Windows 实机运行或 Windows 原生测试，Windows 目标只验证交叉构建和交叉 vet。
- 未执行独立的人工端到端冒烟、Windows Amd64 真机、特定发行版差异或外部网络场景。本记录中的通过结果以实际命令和自动化测试为限。

## 最新工作树全量复验

- 代码状态：HEAD `c3f643a550d455f2e1626e0e14a0dce2dd4ce5b5` 加未提交 Linux 实现。验证开始时 `git status --porcelain=v1` 为 41 项，验证期间并行工作新增了未跟踪的 `workdocs/building/linux-terminal.md`，结束时为 42 项。
- 原始日志：`/tmp/terminal-use-latest-validation-20261219T115741Z/`。
- 被测生产 Go 源码：`cmd/` 与 `internal/` 下 41 个非测试 `.go` 文件。第一次按相对路径执行 `LC_ALL=C sort` 排序，再逐个生成 `sha256sum` 清单并对清单执行 `sha256sum`，得到 `19b9a49b59a81625d84115c82d6689e3bd1d8c6b729bae6cf672aca32dc1f1be`。验证结束时使用相同步骤复算，结果与文件清单均未变化。

生产源码哈希复核命令：

```bash
find cmd internal -type f -name '*.go' ! -name '*_test.go' \
  | LC_ALL=C sort > production-go-files.txt
while IFS= read -r f; do sha256sum -- "$f"; done \
  < production-go-files.txt > production-sha256sums.txt
sha256sum production-sha256sums.txt
```

| 实际命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test -race -count=1 ./...` | `0` | 全部通过，无竞态报告 |
| `go vet ./...` | `0` | 无诊断输出 |
| `env CGO_ENABLED=0 go build -o /tmp/terminal-use-linux-20261219T115741Z ./cmd/terminal-use` | `0` | 静态链接 ELF x86-64，`17338822` 字节 |
| `env CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/terminal-use-windows-20261219T115741Z.exe ./cmd/terminal-use` | `0` | PE32+ x86-64，`17702912` 字节 |
| `env GOOS=windows GOARCH=amd64 go vet ./...` | `0` | 无诊断输出 |
| `python3 tests/linux/linux-e2e-smoke.py --binary /tmp/terminal-use-linux-20261219T115741Z --repo /home/yeecean/my-github/terminal-use-go --report /tmp/terminal-use-linux-e2e-20261219T115741Z.json` | `0` | 5 个分组、104 个步骤全部通过 |

`go test -race -count=1 ./...` 的包耗时为 `cmd/terminal-use` `6.552s`、`internal/attach` `2.729s`、`internal/mcp` `1.757s`、`internal/session` `1.351s`、`internal/terminal` `2.279s`。

E2E 报告记录 `durationSeconds=9.191`。分组结果为 `cli-skills` 6 步、`shell-selection` 5 步、`stdio-core` 42 步、`attach-tui` 29 步、`http-security` 22 步，全部为 PASS。覆盖可执行路径含空格与单引号的 `skills-dir`、Shell 选择与回退、13 个工具的 stdio 契约与操作、Unix Socket 权限与 Attach 重连、Raw Mode 恢复、SIGWINCH、完整 TUI 鼠标交互、HTTP 鉴权与错误拒绝、令牌隔离、重连保留会话，以及 SIGTERM 后进程与 Socket 清理。此前的 Linux 独立端到端冒烟缺口由本节覆盖。

构建产物的 SHA-256 分别为：

```text
00b620c0e59671c2f0df7f83e0605ee6bb877baff2b19c8ae38db73f8015bf19  /tmp/terminal-use-linux-20261219T115741Z
c5d550209237e30107829915a5a02b0d79d4ccc241c0f4087345c3059ce6cbad  /tmp/terminal-use-windows-20261219T115741Z.exe
```

## 契约与历史文件核对

以基线 `5e5a6a6` 为参照，核对以下 119 个基线文件，执行 `git diff --name-status 5e5a6a6 -- <上述文件>` 无输出：

- `internal/mcp/tools.json`，1 个文件。SHA-256 为 `dae04b01b900a924f21108a7aed6e7f0c089498a97f3b7e4047c8cdb44a4e3b6`，基线 blob 与工作区 blob 均为 `fadfc358b60f7942bb4d62183d862a7fb77b949c`。
- `scripts/package-release.ps1`，1 个文件，基线 blob 与工作区 blob 均为 `81a19cedacaf044d380a251e539f2c7a2ac0f9a4`。
- `tests/p0probe/` 17 个基线文件、`tests/testdata/` 7 个基线文件。
- `workdocs/` 91 个基线文件、`RULE.md` 1 个文件、`terminal-use-go-v1-plan.md` 1 个文件。

上述基线文件内容全部保持不变。Windows 实机运行、Windows 原生测试和 Windows race 验证仍未执行，本次 Linux 结论来自交叉构建与交叉 vet 及 Linux 真进程自动化测试。
