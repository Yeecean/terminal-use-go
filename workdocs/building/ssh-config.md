# SSH P1 配置与凭据基础层

- 类型：Building
- 日期：2026-12-20
- 范围：`internal/ssh/config.go`、`internal/ssh/credential.go` 及其单元测试。
- 依据：[SSH 扩展规划](../plans/ssh-module.md)、[SSH P0 记录](ssh-p0.md)、[工作规则](../../RULE.md)。
- 状态：完成本批配置与凭据基础层；未接入 MCP、Session、`tools.json` 或启动参数。

## 实现内容

- 使用标准库严格解析配置和凭据 JSON。
  - 拒绝未知字段、重复对象键、重复 host alias、非法 UTF-8、顶层多值和尾随内容。
  - 配置版本固定为 `1`，`hosts` 至少包含一个条目。
  - 目标只能是直接 `hostname` + `username`，或受信任的 `ssh_config_alias`，两者不可混用。
  - 校验别名、主机名、用户名、绝对路径、选项注入字符、端口和全部超时边界。
  - 默认端口为 `22`，连接超时 `20s`，认证超时 `60s`，ServerAliveInterval `30s`，ServerAliveCountMax `3`。
- 支持四种精确认证对象：`password`、`key`、`agent`、`interactive`。
  - `password` 只保存 `password_ref` 和显式 `automatic` 标志，不保存密码。
  - `key` 只接受绝对 `identity_file`。
  - `agent` 和 `interactive` 不接受额外字段。
- 凭据文件只接受 `version` 和 `passwords`，引用使用同一别名字符集，密码限制为 1..4096 字节并拒绝控制字符。
- Linux `CheckPrivateFile` / `LoadCredentials` 检查常规文件、当前 UID 所有权、`0600` 或更严格权限、可信父目录、符号链接和打开后文件身份一致性。root 拥有的 sticky 目录（例如 `/tmp`）可作为可信父目录。
- 非 Linux 平台的凭据权限检查明确返回 `ErrUnsupportedPlatform`，没有把未经验证的 Windows ACL 当作通过。
- 自动密码读取必须经过 `PasswordGate`；没有 gate、gate 拒绝或 `automatic:false` 时返回 `ErrAutomaticPasswordDisabled`。本批没有实现 OpenSSH 启动、Askpass、Session 或自动登录路径，因此不会绕过该门禁。

## 验证

执行命令：

```sh
gofmt -w internal/ssh/config.go internal/ssh/credential.go \
  internal/ssh/config_test.go internal/ssh/credential_test.go
go test ./internal/ssh
```

结果：通过。测试覆盖默认值、四种认证 schema、未知字段、重复键、目标混用、注入字符、端口/超时边界、凭据大小和字符限制、自动密码 gate、Linux 私有文件权限、符号链接、相对路径及非 Linux 明确错误分支。

本批没有宣称 Windows 权限运行时通过；该平台仍需真实 ACL 验证后才能实现对应检查。P0 记录中的普通密码成功认证和 Windows runtime 仍保持阻塞状态。
