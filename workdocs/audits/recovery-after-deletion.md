# 仓库误删与恢复记录

- 类型：Audit
- 时间：2026-12-03
- 影响：工作目录 `C:\home\Workspace\projects\OwnTerminal` 的全部内容（含 `.git`）被一次清理命令误删，历史提交无法从本地恢复。

## 原因

清理 P2 两级 SSH 临时夹具时，脚本先从已删除的临时记录读取 `$taskDir`，随后执行 `Get-ChildItem $taskDir -Force`。变量为空时该命令列举的是当前目录（仓库根），循环体 `Remove-Item -LiteralPath $_.FullName -Recurse -Force` 依次删除了仓库每个顶层条目。命令属于临时环境清理，未做空值校验，也没有先 `cd` 到明确的目录。

## 恢复方法

从 pi 会话日志（`C:\Users\Haoyang\.pi\agent\sessions\--C--home-Workspace-projects-OwnTerminal--\*.jsonl`）重放删除前的全部写入操作：

1. 提取时间早于删除时刻的 `powershell`、`write`、`edit` 和 `codemode` 调用；按时间戳排序、按调用 ID 去重。
2. 在沙箱目录中依次执行：Python 直接写文件与替换；PowerShell 命令以 UTF-8 脚本运行；`codemode` 片段用本地 Node harness 执行，实现 `tools.read/write/edit/ls/powershell`、`load`、`store`、`text`，并把 `go`、`git` 桩为无操作，保留真实 `gofmt`。
3. 删除类语句（`Remove-Item`、`Stop-Process`、`Start-Process`、`git reset/clean`、`icacls` 等）在重放脚本中逐行改为注释，避免再次破坏文件系统。
4. 以会话中 `store('projectPlan', …)` 保存的原文恢复 `terminal-use-go-v1-plan.md` 初始版本，再重放后续编辑。

重放共执行 1038 个操作（867 条 PowerShell、12 次整文件写入、20 次编辑、139 段 codemode），随后补齐少量未被日志完整覆盖的材料：

- `tests/testdata/upstream/v0.2.1/themes.json`：按锁定上游 `src/emulator/palette.ts` 的四套主题重新导出，现有 `TestScreenshotAllUpstreamThemeColors` 通过。
- `.gitignore`：取自会话中一次成功的读取结果。
- `go.mod`、`go.sum`、`tests/p0probe/go.mod`：按删除前 `go version -m` 记录的版本重新固定并 `go mod tidy`。
- `scripts/package-release.ps1`：按本会话最终版本重写。
- `internal/mcp/http_windows.go` 与 `internal/mcp/http_windows_test.go`：按本会话最终版本重写（重放中的中间版本有未定义符号）。
- `cmd/terminal-use/main_windows.go` 的 HTTP 入口：按最终版本重新加入。

## 当前验证

- `go build ./...`、`go vet ./...` 通过。
- `go test -count=1 ./...` 在恢复树上通过：cmd、attach、mcp、session、terminal 五个包全部 ok。
- 详细发布验证与证据见后续 `p4` 记录与 `workdocs/audits/evidence/`。

## 明确损失与风险

- 原 Git 历史与提交哈希丢失。工作文档中引用的旧提交（如 `3fc1bf0`、`75e7340`）只存在于日志描述，无法再在本仓库检出。
- 恢复结果来自会话日志重放，不保证与删除前的工作树逐字节一致；未在日志中留下内容的临时文件无法恢复。
- 原先的 `workdocs/audits/evidence/*.json` 由临时目录中的测试日志生成，原始临时日志已清理；现在只能从恢复树重新运行测试生成，属于新证据而非原文件。
- 本记录与之后的提交均标注为恢复后状态，不能把删除前的自验结论直接当作当前树已验证。
