# P2 产品 MCP 两级 SSH 回环实测

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 1、6 节 T07。

新增可配置授权目标的产品级测试 `TestProductNestedSSH`；未提供 `P2_SSH_*` 环境时明确跳过。使用临时密钥和固定主机公钥，在本机 WSL 内启动两个仅监听 `127.0.0.1` 的隔离 OpenSSH 服务。真实 Windows 产品 exe 通过 stdio MCP 创建 PowerShell，从 `ssh.exe -tt` 严格校验主机密钥进入第一层，再从第一层 SSH 进入第二层。两层各用求值生成不同的完整输出行，设置 90×20 后在第二层实测 `stty size` 为 `20x90`；依次退出后检查第一层独立环境变量及最后一个 Windows 提示符，并在同一 Session ID 计算 Windows 输出。

正例无 CGO 连续两轮以及产品 exe 和测试进程均启用 race 的测试通过，`go vet ./...` 通过。负例把第二层 known-hosts 改为第一层的文件，同一交互路径在第二层提示符等待处报 `host_key_rejected=true` 并退出 1；诊断只输出分类布尔值，不输出凭据或终端原文。测试开发时一次“最后提示符”断言错误地把读屏结束分隔符当作屏幕内容，已修正测试解析并在真实路径复跑；那次不是产品 SSH 成功或失败的证据。

两台服务均运行在同一 WSL 实例的独立端口，此结果覆盖两层协议和 Windows/WSL 交互，但不覆盖另一物理主机、真实网络故障、第二台授权客户端或跨用户 Named Pipe。临时服务与密钥仅用于当前阶段验证，最终验收后按记录的进程和目录清理。
