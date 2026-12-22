# SSH Session Integration: P2 first batch

- 类型：Building
- 日期：2026-12-20
- 范围：`internal/terminal` 的固定 executable + argv 启动入口
- 依据：`RULE.md`、`workdocs/plans/ssh-module.md`、`workdocs/building/ssh-lifecycle-design.md`
- 状态：本批只完成可独立验证的 terminal 基础；Session 接入明确阻塞，未宣称 P2 完成

## 已完成

新增 `terminal.ProcessSpec` 和 `terminal.StartProcessSpec`。该入口使用 `exec.Command(executable, args...)`，沿用现有 Linux PTY、Windows ConPTY、resize、输出 drain 和 close 生命周期，并通过 `Interactive` 明确 `Terminal.IsCommand` 分类。普通 `terminal.Start(Config)` 仍使用原有 shell/command 路径。

新增 Linux 和 Windows build-tag 测试，验证固定 argv 进程作为交互进程启动且不被归类为 command。没有把密码、helper capability、broker endpoint 或私钥内容加入该 API。

## 当前阻塞

本次被用户中断前尚未安全完成 `internal/session` 的 managed kind、restart policy、身份元数据、一次性 cleanup、不可复活退出状态和生命周期事件接入。因此 SSH launcher 还不能使用该入口创建受管 Session；也没有伪造 SSH connected 状态。

后续 session 批次需要在 `Manager.CreateManaged` 中复用现有容量门禁、PTY、resize、detach、close 和 sweep 语义，并确保 `managed-ssh` 不进入普通 shell tombstone revival。该批没有修改 `internal/mcp`、`tools.json`、README 或 `internal/ssh` launcher/config。

## 验证

本批应执行：

```sh
go test -race ./internal/terminal
go vet ./internal/terminal
```

Linux 原生测试可验证；Windows 测试只在 Windows 原生运行时计入运行验证，交叉编译不替代该验证。若后续验证失败，应在本文件记录具体命令和错误。
