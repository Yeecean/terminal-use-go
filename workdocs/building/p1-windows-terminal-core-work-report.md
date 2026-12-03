# P1 Windows 终端核心工作报告

依据 [P1 开发指令](../plans/p1-windows-terminal-core.md)，已完成 Windows ConPTY 与 VT 生命周期、PowerShell/CMD 配置、分页读取与 PNG、输入和等待、Session Manager、重置与限额，并分别验证、记录和提交。产品范围保持 Windows 宿主；WSL 和 SSH 从 Windows 会话进入。

实施期间通过真实 Windows 重绘录制发现 VT 显式换行残留软换行，已保留上游许可并修复本地 v0.3.3 副本。还补齐主题高亮、四套主题 256 色对照、慢命令静默降级及会话退出/重置/销毁/关停的逐句柄测试。阶段主要提交从 `586034a` 至 `3fc1bf0`，各提交正文均链接对应 Building 文档。

最终代码基线 `3fc1bf0` 的无 CGO 全量测试、构建及 race 全量测试通过；实际执行了本机 WSL/Vim 和回环 SSH。独立 P0 探针 17 项、MCP 冒烟 11 项通过。常规测试中唯一跳过的拒绝访问故障用例已单独注入正反例验证。临时 SSH 服务和密钥已清理。

一次 SSH 测试曾未观察到远端提示符，事后服务和直接认证正常；多次复跑及最终全量均通过，但原始画面未保留，根因仍未知。已加入不泄露密钥路径的故障分类诊断。详细 PASS/BLOCKED、早期失败、验证命令、P2 接口契约与已知限制见 [P1 实施者复验](../audits/p1-windows-terminal-core-verification.md) 和 [脱敏事件摘要](../audits/evidence/p1-windows-validation.json)。尚未进行独立复审，不能宣称 P1 无异常完全验收或 P2–P4 已完成。
