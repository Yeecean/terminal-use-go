# P0 依赖探针

用最小程序验证候选依赖能否真正协同工作，不属于交付物。产物与截图不入库。

当前项目只适配 Windows。下文 Unix 探针和交叉编译说明仅保留为历史实验记录，不再作为开发、维护或验收目标；后续验证以 Windows 原生 ConPTY 及从 Windows 会话启动的 WSL/SSH 为限。当前探针的已知并发与证据缺口见 [P0 复审](../../workdocs/audits/p0-recent-work-review.md)。

```text
go build -o p0probe.exe . && ./p0probe.exe          # 终端链路
go build -o mcpsmoke.exe ./mcpsmoke && ./mcpsmoke   # MCP Go SDK
```

平台差异：Windows 使用 PowerShell + ConPTY；Linux/macOS 使用 `/bin/bash` + 真实 PTY。Linux 二进制可在 WSL 中直接运行：

```text
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o p0probe_linux .
```

`start_unix.go` 补充了 xpty 缺少的控制终端设置（`Setsid` + `Setctty`）。去掉后 bash 会报 `no job control in this shell`，前台进程组判断随之失效。
