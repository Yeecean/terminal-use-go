# P1 产品会话 SSH 交互实测

- 类型：Building；依据：`workdocs/plans/p1-windows-terminal-core.md` 第 6 节 T07 核心路径。
- 环境：Windows 11 build 26200 amd64、Go 1.27.3；本机 WSL Rocky Linux 9.8 的临时回环 OpenSSH 服务。

根模块测试经 `internal/session.Manager` 创建 PowerShell 会话，以系统 `ssh.exe -tt` 连接授权测试端，使用专用私钥和固定的已知主机文件并启用 `StrictHostKeyChecking=yes`。进入远端交互 Shell 后设置独立提示符，单独执行算术输出，显式退出，确认最后一个非空提示符恢复 Windows，再执行 Windows 算术命令。私钥和 known-hosts 路径都包含空格。测试失败不打印包含 SSH 命令或路径的终端画面。

实测服务器仅监听本机回环，使用临时密钥和专用授权文件，禁止密码认证与 root 登录。由于测试授权文件置于 WSL `/tmp` 下，OpenSSH 默认 StrictModes 拒绝 `/tmp` 目录权限；仅在隔离测试服务器配置 `StrictModes no`，目录本身为当前用户私有。客户端的严格主机密钥校验保持开启；没有更改用户现有 SSH 配置或 authorized_keys。

无 CGO 正例及 race 实机正例均通过。将 known-hosts 替换为含空格路径的空文件时，连接被拒绝，测试退出 1，空文件保持零字节；临时 overlay 只省略远端 `exit` 时，同一测试无法观察到 Windows 提示符并退出 1。未设置 `P1_SSH_HOST`、`P1_SSH_USER`、`P1_SSH_KEY` 或 `P1_SSH_KNOWN_HOSTS` 时测试显式 SKIP；跳过不能计为 SSH 验收通过。

该结果只覆盖本机回环测试端，不覆盖独立物理主机、远程网络条件或两级 SSH 嵌套。临时服务和密钥由本轮最终验证后清理。
