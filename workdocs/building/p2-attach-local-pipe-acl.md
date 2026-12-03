# P2 Windows Named Pipe 本机访问边界

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 4 节。

引入 Microsoft `go-winio v0.6.2` 创建字节模式 Named Pipe。监听器从本进程访问令牌取得当前账户 SID，创建保护 DACL，仅授予该 SID 完全访问；所用库版本在创建管道时设置 `FILE_PIPE_REJECT_REMOTE_CLIENTS`。创建失败直接返回错误，不退回宽松 ACL。

Windows 实机测试连接真实管道，从实际句柄读取安全描述符，确认 DACL 恰有当前账户一个 ACE；另建只允许其他系统账户 SID 的测试管道，当前账户连接被拒绝。临时 overlay 增加 Everyone ACE 后，原 DACL 断言失败并退出 1。普通三轮、race 两轮和 `go vet ./...` 通过。未持有另一真实 Windows 用户的授权凭据，因此尚不能把本次替代 SID 拒绝测试写成跨账号实机验收；远程机器的 SMB 管道拒绝也尚未从第二台设备实测。

本提交仅实现局部管道监听器，尚未把其注册给会话或对用户公开 Attach 命令。分发时须按实际依赖保留 `go-winio` 许可。
