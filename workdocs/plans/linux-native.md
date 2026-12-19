# 原生 Linux 宿主适配

Plan · 2026-12-19 · feat/linux-support · 基线 5e5a6a6

依据用户授权及 [工程规划书](../../terminal-use-go-v1-plan.md)，本分支以本文覆盖 [仅 Windows 范围](windows-only-scope.md) 和 V1 的平台限制，增加 linux/amd64 无 CGO 宿主。保留 Windows amd64、上游 v0.2.1 的 13 个工具、tools.json 和帧协议。历史证据、tests/p0probe、Windows 打包脚本保持原样。不涉及 macOS、发布或推送。

## 初查与门槛

Linux x86_64，which 可见 bash、sh、gcc，未找到 go、vim，fc-list 可见 Noto Sans CJK 与文鼎字体。cmd 和 internal 的 27 个生产 Go 文件均使用 Windows 后缀。先核实 Go 1.27.3 和锁定依赖能否获取，保留 go.mod 版本与本地 vt replace。缺工具链或依赖时单列阻塞，替代环境结果独立记录，不以静态检查代替构建。各项验证后独立提交，正文引用对应 Building 或 Audit 路径。

## 拆分与顺序

1. 终端与会话。internal/terminal 的输入、键鼠、读取、高亮、正则、重置、订阅、等待和 VT 循环以及 session/manager 改通用文件。config、spawn、terminal 中的平台部分保留 Windows 句柄、ConPTY、PowerShell/CMD 语义。Linux 复用现有 PTY 依赖，按 SHELL、/bin/bash、/bin/sh 选择，显式 shell 优先，处理 login、cwd、env 和单参数 -c 命令。控制终端、前台任务与 shell 进程组分别核查，退出排空尾部数据，处理 EOF/EIO，避免重复 Wait、关闭阻塞和误杀。截图共用渲染，拆分 YaHei 和系统 CJK 探测，无字体仍输出 PNG。核查直接依赖许可证和本地 vt 编译。
2. internal/attach 共享 frame、server、客户端帧处理。Windows 保留管道 ACL 与控制台恢复。Linux 私有目录 0700、UDS 0600、对端 UID 校验，独占路径，清理自有端点，避免误删他人文件。保持重置后可重连，处理 Ctrl+]、raw 恢复及 --resize 初始尺寸和 SIGWINCH。
3. cmd/terminal-use/main 和 internal/mcp 共享入口、传输和工具实现，隔离平台信号及命令引用，POSIX 路径覆盖空格和单引号。检查 HTTP 令牌过滤、skills-dir、服务退出。按依赖顺序集成，纯逻辑测试共用，平台测试分开。README 补充 Linux 使用说明。
4. 综合验收。逐项记录命令、环境、实际结果、失败和复测。未验证的实现不提交。

## 验证矩阵

|范围|目标|
|---|---|
|Linux|go test -race ./...（测试用 CGO）、go vet ./...、CGO_ENABLED=0 go build ./cmd/terminal-use|
|stdio|initialize、tools/list 与基线比对、create/type/wait/read/resize/screenshot/reset/destroy、命令退出、真实 TUI|
|HTTP|回环拒绝缺失和错误令牌、成功认证、日志及子进程环境无令牌、信号退出|
|Attach|权限、双向输入回放、尺寸同步、脱离恢复、重连、销毁和退出清理|
|资源|并发与重置、前后台进程退出、截图有无字体、从其他目录找 skills|
|Windows|CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/terminal-use 和 GOOS=windows GOARCH=amd64 go vet ./...|

Windows 真机、WSL、远程 SSH、跨发行版及物理多账号不预设通过。强杀后残留、脱离会话的进程和字体格式兼容性按证据列出限制。
