# README 双语文档更新

- 类型：Building
- 范围：将项目 README 改为中文主文档并补充英文对应内容，修正 managed SSH 密码认证的过时描述。
- 依据：`RULE.md`、`workdocs/building/ssh-password-go-integration.md`、`workdocs/building/shared-keepalive.md`、`workdocs/audits/linux-e2e.md`。

## 变更

- 保留 Windows amd64 与 Linux amd64 的平台说明。
- 说明 13 个上游基础 MCP 工具、Linux 原生 PTY、Unix Domain Socket Attach、HTTP 鉴权和共享终端保活。
- 补充 managed SSH 的四个扩展工具、自动密码认证、严格 `known_hosts`、远端 PTY、resize 和清理行为。
- 明确 `ssh_config_alias`、ProxyJump、MFA、Windows 真机等尚未完成或尚未覆盖的范围。
- 同时提供中文和英文说明，避免 README 继续声明 password authentication 必然返回 `unsupported_auth`。

## 验证

实际执行：

```text
git diff --check -- README.md
git fetch origin feat/linux-support
git rev-list --left-right --count HEAD...origin/feat/linux-support
```

结果：

- README 空白和冲突标记检查通过。
- 远端分支同步检查结果为本地领先 18 个提交、落后 0 个提交。
- 本次仅修改文档，未重复运行全量 Go 测试。README 引用的构建、race、vet、Linux E2E 和 SSH 集成结果均以对应 Building/Audit 记录为准。

## 未覆盖

- 未在本次文档修改中执行 Windows 真机测试。
- README 仍不代表尚未完成的 SSH 高级能力已经实现，相关限制已在文档中明确列出。
