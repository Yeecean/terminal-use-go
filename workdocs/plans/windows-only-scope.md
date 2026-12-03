# 当前版本仅适配 Windows

- 类型：Plan
- 日期：2026-12-02
- 决策来源：用户明确要求“现在只适配 Windows”
- 关联复审：[近期 P0 工作复审](../audits/p0-recent-work-review.md)

## 决策

当前开发和验收只面向 Windows 宿主机。必须支持 ConPTY、PowerShell、CMD、Windows Named Pipe Attach、本地/远程 MCP，以及从 Windows 会话启动的 WSL 和 SSH。

原生 Linux、macOS、Unix PTY、Unix Domain Socket、Unix 前台进程组适配和跨平台构建承诺均不在当前范围内。进入 WSL 或 SSH 不等于支持对应系统的原生宿主版本。

## 已同步的规则

- [工程规划书](../../terminal-use-go-v1-plan.md) 升级为 1.1，平台原则、架构、工程结构、依赖、Wait、Attach、P0/P4 和 T16 均改为 Windows 范围。
- [V1 开发指令](v1-development-instructions.md) 以 Windows 验证作为 P0 门禁，并加入近期复审要求的探针整改。
- [P0 探针说明](../../tests/p0probe/README.md) 标明 Unix 内容仅为历史实验记录。

已有的 `start_unix.go`、Unix 采集分支和 WSL2 真实 PTY 结果保留为历史证据，不删除或改写既有结论，但不再投入适配、维护或验收。后续产品代码不新增 Unix 实现，也不将历史交叉编译结果写成支持声明。

## 当前执行顺序

1. 关闭复审中的 A1 数据竞争和 A2 探针证据缺口，重跑 Windows 原生及竞态验证。
2. 验证 Go 链路的 Windows → WSL 和授权 SSH 场景；上游 Node.js 的 WSL 记录不能替代该项。
3. 完成许可证、字体资产及其余 Windows P0 验收，再决定是否进入 P1。
4. P2 的 Attach 只实现 Windows Named Pipe；P4 只交付和验收 Windows 版本。
