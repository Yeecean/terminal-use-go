# 共享交互终端保活验收

依据 [保活方案](../plans/shared-keepalive.md) 在 Linux amd64 工作树集成验收。保活仅作用于同一服务生命周期内的交互式 Shell。通过审查 Sweep、Create、Prepare 确认空闲和容量保护使用同一条件，满额检查早于进程启动。列表直接读取 Hub 启动监听时记录的路径，无独立缓存，无需创建或连接端点。

## 实测通过

以下命令使用临时目录 d 存放二进制。包含列表 Linux 集成测试的复验中 5 个 Go 包通过，原冒烟 5/5 组、新冒烟 2/2 组通过。

```sh
export PATH=$HOME/.local/bin:$PATH
d=$(mktemp -d)
go test -race -run TestKeepAlive -count=10 -timeout=120s ./internal/session
CGO_ENABLED=0 go build -o "$d/terminal-use" ./cmd/terminal-use
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$d/terminal-use.exe" ./cmd/terminal-use
go vet ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...
go test -race -count=1 -timeout=120s ./...
python3 -B tests/linux/linux-e2e-smoke.py --binary "$d/terminal-use"
python3 -B tests/linux/shared-smoke.py --binary "$d/terminal-use"
git diff 74d62c7 --check
```

- 真实 PTY 两次 Ctrl+] 脱离，按列表命令回连，PID、Shell 变量与工作目录不变。第二个终端保持独立。两个 HTTP 客户端共享操作，销毁其中一个终端不影响另一个。
- stdio EOF 和 HTTP SIGTERM 均关闭服务并清理终端和套接字。原 13 工具契约保留。
- 空闲和满额用控制时间与小容量验证，未实际等待六小时或用 50 个 PTY 做满载测试。Windows 未真机执行。服务停止、机器重启、显式退出、硬重置或销毁均不保证原进程状态。一次性 command 会话继续沿用原策略。
