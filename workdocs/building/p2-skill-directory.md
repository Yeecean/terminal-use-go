# P2 Windows Agent Skill 与 skills-dir

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 4 节。

按固定上游 `terminal-use v0.2.1` 复制 Agent Skill 及三份参考资料，随目录保留 Computer Agent Labs 的 MIT 许可和来源信息。针对 Windows 修改 Shell 等待的静默推测、PowerShell/CMD 的 login 行为、WSL 中的 POSIX 按键，并增加可直接复制的创建、输入、pattern、批处理、读屏、截图、Attach 与销毁示例。

新增 `terminal-use skills-dir`：从正在运行的 exe 所在目录查找 `skills/terminal-use/SKILL.md`，路径缺失时返回 stderr 错误而不是不存在的目录。产品集成测试将 exe 与 Skill 放在带空格的独立目录、从另一工作目录运行，验证返回的准确路径和内容；临时移走该目录下的 SKILL.md 后，同一命令非零退出且 stdout 为空。普通产品测试两轮和产品 exe 与测试进程均启用 race 的测试、`go vet ./...` 通过。

含空格路径的产品测试中再次观察到硬重置后命令先回显、实际输出稍后出现；测试改为调用 `terminal_wait` 匹配独立结果行，再检查状态。这与 Skill 中的 Windows 等待提示一致，不能将静默当作进程完成。发布包安装路径和无 Go 环境使用尚待 P4 验证。
