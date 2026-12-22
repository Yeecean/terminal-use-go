# 共享交互终端保活

在 feat/linux-support 上调整 v1 的空闲与容量策略。所有 terminal_create 交互会话都有 attach 端点，脱离后仍需保留原 PTY 和进程。服务启动默认 --keep-alive=true，设为 false 恢复原策略。内部 session.Options 零值保持兼容。command 一次性任务沿用原策略。

- Building A 在 session.Manager 和 CLI 中保护交互会话，覆盖 Sweep 与创建、复活时的淘汰。仍限制 50 个，优先淘汰可回收项，均受保护则明确报错，不丢原会话。用模拟时钟和小容量测试，验证显式销毁和关闭。
- Building B 在 terminal_list 的存活交互会话旁提供精确的本机 attach 命令，复用平台引用，不改变 13 工具 schema。说明标签、重连和清理。
- Audit 使用真实 Linux PTY 脱离、重连验证 PID、变量和目录，验证 HTTP 跨客户端，运行 race、vet、双平台无 CGO 构建及 Windows vet。Windows 真机未安排。
- 不注入心跳按键，不绕过主动 exit、reset、destroy 或服务关闭。跨 MCP 客户端使用常驻 HTTP 服务，stdio EOF 仍关闭服务。无后台守护进程或重启恢复。
