# Android 手机目标

Building · 2026-12-22 · `main`

## 目标

为手机增加独立的 Android arm64 目标，使用 Go 的 `GOOS=android GOARCH=arm64` 构建，同时保留 Linux 的 PTY、Attach 和 SSH 实现。手机专用差异集中在 `ANDROID/arm64/src/terminalandroid`：

- 默认 shell 优先 `$SHELL`，再选 Termux 的 `$PREFIX/bin/bash` / `$PREFIX/bin/sh`、`/bin/bash`、`/bin/sh`、`/system/bin/sh`。
- 截图优先探测 Android 系统 CJK 字体（Noto CJK、DroidSansChinese 等），再回退到 Linux 探测。
- Attach 在 `$XDG_RUNTIME_DIR` 不可用时使用 `/tmp`；没有 `/tmp` 时使用 `$TMPDIR` 或 `$PREFIX/tmp`。

## 结构

- `ANDROID/arm64/src/cmd/terminal-use/`：手机入口。
- `ANDROID/arm64/src/terminalandroid/`：手机默认 shell 与字体。
- `ANDROID/arm64/scripts/`：`build.sh` 与 `package-release.sh`。
- `internal/platform/select_android.go`：Android 下的平台实现选择。

## 验证

环境：当前 Android 15 内核 aarch64 手机，Ubuntu 24.04 proot，Go `1.27.3 linux/arm64`。

| 验证 | 结果 |
| --- | --- |
| `ANDROID/arm64/scripts/build.sh` | 通过，生成 `ANDROID/arm64/bin/terminal-use-android-arm64` |
| Android 二进制 `--version` | 输出 `0.2.1-go.1` |
| `tests/linux/linux-e2e-smoke.py`（Android 二进制） | 5 组 104 项全部通过 |
| `GOOS=android go vet ./ANDROID/... ./internal/... ./linux/...` | 通过 |
| Android 测试交叉编译（`go test -exec=/bin/true -run '^$'`） | 通过 |
| Linux/Windows 产品构建 | 通过 |

Android 二进制使用手机上的 `/system/bin/linker64`。当前 proot 环境缺少 `/linkerconfig/ld.config.txt` 时会打印 linker 警告，但 MCP stdio、PTY、Attach 和端到端测试均正常。尚未在原生 Termux 环境或其他 Android 架构上验证。
