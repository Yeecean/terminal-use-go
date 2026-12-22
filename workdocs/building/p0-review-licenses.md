# P0 依赖与许可清单

- 类型：Building
- 依据：`workdocs/plans/p0-windows-review-fixes.md` 第 7 节。
- 说明：原文件在 2026-12-03 仓库误删中丢失（日志中只留下生成脚本，依赖当时的临时构建清单）。本文件按恢复后的实际构建重新生成，属于新记录；发布包内的完整许可文本由 `scripts/package-release.ps1` 收集，见 `THIRD_PARTY_NOTICES.md`。
- 环境：Windows 11 build 26200 amd64，Go 1.27.3，`CGO_ENABLED=0`。

| 模块 | 版本 | 许可文件 |
| --- | --- | --- |
| github.com/Microsoft/go-winio | v0.6.2 | LICENSE |
| github.com/charmbracelet/colorprofile | v0.4.3 | LICENSE |
| github.com/charmbracelet/ultraviolet | v0.0.0-20260812204455-68fa937c71be | LICENSE |
| github.com/charmbracelet/x/ansi | v0.11.8 | LICENSE |
| github.com/charmbracelet/x/conpty | v0.2.0 | LICENSE |
| github.com/charmbracelet/x/term | v0.2.2 | LICENSE |
| github.com/charmbracelet/x/windows | v0.2.2 | LICENSE |
| github.com/charmbracelet/x/xpty | v0.1.4 | LICENSE |
| github.com/clipperhouse/displaywidth | v0.11.0 | LICENSE |
| github.com/clipperhouse/uax29/v2 | v2.7.0 | LICENSE |
| github.com/creack/pty | v1.1.24 | LICENSE |
| github.com/dlclark/regexp2 | v1.11.5 | LICENSE |
| github.com/google/jsonschema-go | v0.4.3 | LICENSE |
| github.com/lucasb-eyer/go-colorful | v1.4.1 | LICENSE |
| github.com/mattn/go-runewidth | v0.0.28 | LICENSE |
| github.com/modelcontextprotocol/go-sdk | v1.9.0 | LICENSE |
| github.com/muesli/cancelreader | v0.2.2 | LICENSE |
| github.com/rivo/uniseg | v0.4.7 | LICENSE.txt |
| github.com/segmentio/asm | v1.1.3 | LICENSE |
| github.com/segmentio/encoding | v0.5.4 | LICENSE |
| github.com/xo/terminfo | v1.0.0 | LICENSE |
| github.com/yosida95/uritemplate/v3 | v3.0.2 | LICENSE |
| golang.org/x/image | v0.45.0 | LICENSE |
| golang.org/x/oauth2 | v0.35.0 | LICENSE |
| golang.org/x/crypto | v0.47.0 | LICENSE |
| golang.org/x/sync | v0.22.0 | LICENSE |
| golang.org/x/sys | v0.47.0 | LICENSE |
| golang.org/x/text | v0.41.0 | LICENSE |
| golang.org/x/time | v0.15.0 | LICENSE |
| tuios.dev/progstatus | v0.1.0 | LICENSE |
| tuios.dev/shot | v0.2.1 | LICENSE |
| tuios.dev/vt | v0.3.3 | LICENSE, NOTICE |

## 说明

- `tuios.dev/vt` 通过根模块 `replace` 指向 `third_party/tuios-vt`，保留上游 MIT 许可与 `NOTICE`；上游修复后应验证并移除替换。
- 截图使用 `golang.org/x/image` 的 Go Mono 字体（BSD-3-Clause，Go Authors）；运行时可回退 `C:\Windows\Fonts\msyh.ttc`，该字体不随包分发。
- 上游 terminal-use v0.2.1 为 MIT，Copyright (c) 2026 Computer Agent Labs, Inc.；Skill 目录保留其许可与来源文件。
- 发布前仍需按实际产物核对全部许可、版权声明与字体声明。
