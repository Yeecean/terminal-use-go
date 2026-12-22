# Linux 适配基线验证

类型：Audit · 2026-12-19 · `feat/linux-support` · 基线 `5e5a6a6af1894722eb9da5a7f19e61618e1e98b4`

本次在隔离临时目录中导出基线，验证 Windows 交叉构建和 vet，以及 Linux 无 CGO 编译本地替换的 `tuios.dev/vt`。三项命令退出码均为 `0`。本记录只证明构建与环境准备结果，不代表 Windows 或 Linux 已通过运行验收。范围依据见 [Linux 适配计划](../plans/linux-native.md)。

## 环境与工具链

- 宿主：Ubuntu 26.04.1 LTS，Linux `x86_64`，内核 `7.0.0-48-generic`，用户 `uid=1000(yeecean)`。
- Shell：`/bin/bash`、`/bin/sh -> dash` 可用，`zsh`、`fish`、`tmux` 未安装。
- 编译工具：`gcc 15.2.0`、`make`、`curl`、`tar`、`gzip`、`sha256sum`、`git` 可用。
- 终端与字体工具：`script`、`stty`、`fc-list`、`fc-match` 可用。`fc-list :lang=zh` 找到 Noto Sans CJK SC、Noto Serif CJK SC、Droid Sans Fallback、AR PL UMing/UKai 等字体。
- 初始状态：PATH 中没有 `go`。

Go 1.27.3 从官方地址下载并只安装到用户私有目录：

```bash
curl -fsSL 'https://go.dev/dl/?mode=json&include=all' \
  -o "$HOME/.cache/go-downloads/go-downloads.json"
curl -fL 'https://go.dev/dl/go1.27.3.linux-amd64.tar.gz' \
  -o "$HOME/.cache/go-downloads/go1.27.3.linux-amd64.tar.gz"
mkdir -p "$HOME/.local/opt/go1.27.3"
tar -C "$HOME/.local/opt/go1.27.3" --strip-components=1 \
  -xzf "$HOME/.cache/go-downloads/go1.27.3.linux-amd64.tar.gz"
ln -sfn "$HOME/.local/opt/go1.27.3/bin/go" "$HOME/.local/bin/go"
ln -sfn "$HOME/.local/opt/go1.27.3/bin/gofmt" "$HOME/.local/bin/gofmt"
```

归档大小为 `70588678` 字节，实际 SHA-256 为 `65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40`。该值同时与 `go.dev/dl/?mode=json&include=all` 的发布元数据及 `https://dl.google.com/go/go1.27.3.linux-amd64.tar.gz.sha256` 的响应一致。`https://go.dev/dl/go1.27.3.linux-amd64.tar.gz.sha256` 在该日期返回的是跳转 HTML，因此未将其作为校验值。

安装后核验：

```text
$ command -v go
/home/yeecean/.local/bin/go

$ go version
go version go1.27.3 linux/amd64

$ go env GOROOT GOPATH GOMODCACHE GOPROXY GOSUMDB GOTOOLCHAIN GOOS GOARCH CGO_ENABLED
/home/yeecean/.local/opt/go1.27.3
/home/yeecean/go
/home/yeecean/go/pkg/mod
https://proxy.golang.org,direct
sum.golang.org
auto
linux
amd64
1
```

在仓库中执行 `GOFLAGS=-mod=readonly go mod download` 退出 `0`，本地模块缓存中发现 192 个条目。关键模块包括 `github.com/charmbracelet/x/xpty@v0.1.4`、`github.com/creack/pty@v1.1.24`、`github.com/charmbracelet/x/termios@v0.1.1`、`github.com/modelcontextprotocol/go-sdk@v1.9.0`、`tuios.dev/shot@v0.2.1` 和 `golang.org/x/sys@v0.47.0`，`tuios.dev/vt` 指向本地 `third_party/tuios-vt`。执行前后 `go.mod`、`go.sum` 的 SHA-256 和仓库状态未变化。

## 隔离基线与命令结果

基线由 `git archive 5e5a6a6` 导出到 `/tmp` 下的独立临时目录。归档命令退出 `0`，包含 491 个目录项。导出时出现两条 `bytes, is not a valid attribute name: third_party/tuios-vt/.gitattributes:1` 提示，来源是基线内 `.gitattributes` 的 BOM，不影响归档退出码和随后构建。

| 检查 | 实际命令（在导出的临时目录执行） | 结果 |
| --- | --- | --- |
| Windows 无 CGO 构建 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/terminal-use` | 退出 `0`，生成 `terminal-use.exe` |
| Windows 静态检查 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` | 退出 `0`，无诊断输出 |
| Linux 本地 VT 构建 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build tuios.dev/vt tuios.dev/vt/snapshot` | 退出 `0` |

Windows 构建产物核验：

```text
terminal-use.exe: PE32+ executable for MS Windows 10.00 (console), x86-64, 16 sections
size_bytes=17689088
sha256=210c5d34567c226daafbb4e78dfc792bfeaf54c87bca25ab3ecbbb96f674a8d8
```

`go version -m terminal-use.exe` 报告 `go1.27.3` 和模块路径 `terminal-use-go/cmd/terminal-use`。Linux VT 构建前以 `go list -m` 核验 `tuios.dev/vt` 的版本为 `v0.3.3`，其目录及 `./third_party/tuios-vt` 替换路径均位于导出临时副本中。

## 未覆盖项

- 未运行 Windows 实机，也未做 Windows 原生测试或 race 验证。上述结果只覆盖交叉编译与交叉 `go vet`。
- 未构建基线 Linux 产品二进制，也未验证 Linux PTY、Attach、截图、MCP 或进程回收。基线在该时点没有 Linux 平台实现。
- 未执行 `go test ./...`、`go test -race ./...` 或字体缺失场景。本文件不据此声明任何平台运行支持。
