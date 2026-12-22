# SSH launcher 安全 argv 边界

- 类型：Building
- 日期：2026-12-20
- 范围：`internal/ssh/launcher.go` 与 launcher 单元测试
- 依据：`workdocs/plans/ssh-module.md`、`workdocs/building/ssh-p0.md`、`workdocs/building/ssh-lifecycle-design.md`、`RULE.md`
- 状态：实现完成；launcher 定向验证通过

## 实现

本批新增独立 `internal/ssh` launcher。它只生成固定 OpenSSH 可执行文件的 `exec.Cmd` 和 argv，不启动 shell、不接受命令字符串、不接入 Session/MCP，也不实现自动密码、MCP 工具或 Session 生命周期。

- `NewLauncher` 固定绝对 OpenSSH 可执行文件；alias 模式另外固定一个绝对、受管理员信任的 OpenSSH 配置文件。
- 直连目标使用 `-F /dev/null`（Windows 为 `NUL`），alias 目标使用固定配置文件；alias 不能混入显式 hostname、username 或 port。
- 所有模式强制 `StrictHostKeyChecking=yes`、显式 `UserKnownHostsFile`、`GlobalKnownHostsFile=none`、`UpdateHostKeys=no`，并固定连接超时和 ServerAlive 参数。
- key 模式只允许绝对 identity 文件并设置 `IdentitiesOnly=yes`；agent 模式可绑定绝对 agent socket；interactive 模式显式保持 `BatchMode=no`。
- 目标 host、alias、username、port、路径均经过无控制字符和选项注入校验。端口、用户和 alias 不通过 shell 解析。
- `CommandContext` 使用 `exec.CommandContext`，`cmd.Env` 明确设为空；agent socket 也必须显式作为非秘密 argv 选项传入。密码没有字段，也不会进入 argv 或环境。`password` auth mode 返回 `password_forbidden`。
- 错误通过 `ErrorKind`、`KindOf` 和 `errors.Is` 提供稳定分类，错误文本不回显被拒绝的值。

## 固定 argv

固定公共参数为：

```text
-F <trusted-null-or-config>
-o StrictHostKeyChecking=yes
-o UserKnownHostsFile=<validated path>
-o GlobalKnownHostsFile=none
-o UpdateHostKeys=no
-o ConnectTimeout=20
-o ServerAliveInterval=30
-o ServerAliveCountMax=3
-tt
```

直连目标追加 `-p <port> -l <username> <hostname>`；alias 目标只追加 alias。launcher 没有任意 SSH options 字段，因此调用方不能把 `ProxyCommand`、`StrictHostKeyChecking=no` 或其他 shell 片段注入 argv。alias 配置中的管理员跳板行为仍属于管理员配置的信任边界。

## 错误分类

`invalid_executable`、`invalid_config`、`invalid_target`、`invalid_host`、`invalid_alias`、`invalid_username`、`invalid_port`、`invalid_known_hosts`、`invalid_identity`、`invalid_agent`、`unsupported_auth` 和 `password_forbidden` 均可由测试通过 `KindOf` 或 `errors.Is` 判断。

## 验证记录

在 Linux amd64 工作区执行并通过：

```sh
go test ./internal/ssh/launcher.go ./internal/ssh/launcher_security_test.go
go test -race ./internal/ssh/launcher.go ./internal/ssh/launcher_security_test.go
go vet ./internal/ssh/launcher.go ./internal/ssh/launcher_security_test.go
```

完整 `go test ./internal/ssh` 已执行但未通过：工作区另有未跟踪的 SSH 配置/凭据实现及其测试，`TestLoadCredentialsLinuxPrivateFilePolicy` 使用 `t.TempDir()` 后被该实现的父目录权限检查拒绝（`private file parent is writable by group or others`）。本批未修改这些不在授权范围内的文件。launcher 源文件和测试使用上述 file-list 命令独立通过；未执行 Windows 真机运行验证，也未实现或验证自动密码路径。
