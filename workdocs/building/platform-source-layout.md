# 平台源码与产物分层

Building · 2026-12-22 · `main`

## 目标

把平台专用实现从共享 Go 包中拆出，按 `WINDOWS/<arch>` 与 `linux/<arch>` 分层；共享引擎保留一份，避免把同一份 Linux 实现复制到 amd64 和 arm64。构建产物分别落到对应架构的 `bin/` 与 `dist/`。

## 结构

- `internal/`：跨平台共享代码。
- `internal/platform/`：平台接口和按 `GOOS` 选择实现的薄选择器。
- `internal/app/`：原 `cmd/terminal-use` 的共享 CLI/HTTP/Attach 逻辑。
- `WINDOWS/amd64/src/`：Windows/amd64 的专用实现与入口。
- `linux/common/src/`：Linux amd64/arm64 共用实现与入口。
- `linux/amd64/src/`、`linux/arm64/src/`：架构特化覆盖目录，目前为空。
- `WINDOWS/amd64/scripts/`、`linux/scripts/`：平台构建与发布脚本。

## 验证

环境：Linux `aarch64`，Go `1.27.3 linux/arm64`，`CGO_ENABLED=0`。

| 验证 | 结果 |
| --- | --- |
| `go vet ./...` | 通过 |
| `go test -count=1 ./...` | 通过（Linux 宿主）；曾出现一次外部资源竞争下的 Attach CLI 时序失败，目标包连测 3 次通过 |
| `tests/linux/linux-e2e-smoke.py`（arm64 二进制） | 5 组 104 项全部通过 |
| `GOOS=windows GOARCH=amd64 go vet ./...` | 通过 |
| Windows 测试交叉编译（`go test -exec=/bin/true -run '^$' ./...`） | 通过 |
| `linux/arm64`、`linux/amd64`、`windows/amd64` 产品构建 | 均退出 0 |

尚未在 Windows 真机运行测试或端到端验证；Windows 结果仅覆盖交叉编译和 vet。
