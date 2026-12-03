# P4 发布打包

- 类型：Building；依据：`workdocs/plans/p2-p4-windows-v1-delivery.md` 第 6–7 节。

## 交付物

`scripts/package-release.ps1` 以 `CGO_ENABLED=0` 和 `-trimpath` 构建 `terminal-use.exe`，核对 exe `--version` 与版本参数一致，然后组装发布目录：

- `terminal-use.exe`、`README.md`、`LICENSE`（MIT，本项目）、`NOTICE`（上游 terminal-use v0.2.1、`tuios.dev/vt` 本地补丁、Go Mono 字体、运行时 Microsoft YaHei 声明）。
- `skills/`（含上游 Skill 的许可证与来源文件）。
- `third_party_licenses/<module>/`：按实际链接进二进制的模块复制 `LICENSE`/`NOTICE` 原文；`tuios.dev/vt` 标注为 `third_party/tuios-vt` 本地补丁并包含其 `NOTICE`。
- 由脚本生成的 `THIRD_PARTY_NOTICES.md` 表格，列出每个模块及其版本。
- `terminal-use-<版本>-windows-amd64.zip` 与同名 `.sha256`。

脚本本身在 PowerShell 5.1 下运行；生成文本使用无 BOM UTF-8。打包过程不修改仓库。

## 已执行

最终源提交 `be1e242` 上运行脚本，产出 `terminal-use-0.2.1-go.1-windows-amd64.zip`，大小约 9.5 MB。

解压到临时目录后运行 `TestPackagedRelease`（`PRODUCT_RELEASE_DIR` 指向解压目录）：发布目录文件齐全；`--version` 为 `0.2.1-go.1`，与压缩包命名一致；`skills-dir` 返回解压目录下的 `skills`；`attach --help` 含 `Ctrl+]`，缺会话的 `attach` 以非零退出并在 stderr 给出诊断；stdio MCP 初始化、13 个工具、创建会话、两次输入、`pattern` 等待、真实 PNG 截图与销毁全部通过。子进程环境只保留 `%SystemRoot%\System32`、`WindowsPowerShell\v1.0` 和 `%SystemRoot%`，不含 Go 或 Node 路径。同一解压 exe 通过 `TestHTTPTransport` 的 HTTP 认证会话测试。

当前测试会话为中等完整性、Administrators 组为 deny-only，即非提权用户令牌；但仍使用同一 Windows 账户与同一台机器，未在全新用户配置或无 Go/Node 安装的另一台设备上验证。

## 未覆盖

未在另一台无 Go、无 Node 的 Windows 设备或全新用户配置文件上解压运行；未执行代码签名、SmartScreen 信誉或杀毒软件扫描。压缩包未包含源码（按计划源码随仓库交付）。
