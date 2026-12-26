# terminal-use-go

## 中文文档

`terminal-use-go` 是一个 Go 编写的 MCP 终端服务。它在 Windows amd64 和原生 Linux amd64/arm64 上创建真实终端会话，支持智能体操作终端，也支持人类用户 Attach 回同一个会话继续工作。

项目保持上游 [terminal-use](https://github.com/computer-agent-labs/terminal-use) v0.2.1 的基础契约（`df3a3d4531dbb63ece50ce534a5044bcca017c68`），包括 13 个基础工具的名称、参数、默认值和内置 `tools.json`。运行时不需要 Node.js，也不需要 CGO。

### 平台支持

- Windows amd64：ConPTY、PowerShell、CMD、WSL、本地 SSH 和 Windows Named Pipe Attach。
- Linux amd64/arm64：原生 Unix PTY、POSIX shell（依次使用 `$SHELL`、`/bin/bash`、`/bin/sh`）和 Unix Domain Socket Attach。
- Android arm64（手机）：Go Android 目标，复用 Linux PTY/Attach/SSH 实现，并带 Termux/Android shell 与系统 CJK 字体探测。

Windows 发布包由 `WINDOWS/amd64/scripts/package-release.ps1` 生成 `terminal-use-<version>-windows-amd64.zip`。Linux 使用标准 Go 工具链从源码构建，`linux/scripts/build.sh [amd64|arm64]` 会把二进制放到对应架构的 `bin/`。

### 从源码构建

当前 `go.mod` 要求 Go 1.27.3。

```sh
# 本机 Linux（amd64 或 arm64）
CGO_ENABLED=0 go build ./linux/common/src/cmd/terminal-use

# 指定 Linux 架构
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o linux/arm64/bin/terminal-use-linux-arm64 ./linux/common/src/cmd/terminal-use

# Windows amd64
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o WINDOWS/amd64/bin/terminal-use.exe ./WINDOWS/amd64/src/cmd/terminal-use

# Android arm64（手机）
ANDROID/arm64/scripts/build.sh
```

### 源码与产物布局

- `WINDOWS/amd64/src/`：Windows/amd64 专用实现与入口；`WINDOWS/amd64/scripts/` 是发布脚本。
- `linux/common/src/`：Linux amd64/arm64 共用实现；`linux/amd64/src/` 和 `linux/arm64/src/` 只放架构特化代码。
- `ANDROID/arm64/src/`：手机目标与 Android 默认可执行文件；`ANDROID/arm64/scripts/` 是手机构建和打包脚本。
- `internal/`：跨平台共享代码；`internal/platform/` 负责选择对应平台的实现。
- `*/bin/` 和 `*/dist/`：各架构的构建产物与发布包，默认不提交到 git。

### 手机（Android arm64）

`ANDROID/arm64/scripts/build.sh` 生成 `ANDROID/arm64/bin/terminal-use-android-arm64`。它使用 Go 的原生 Android 构建，需要手机提供 `/system/bin/linker64`；当前的 DSH Ubuntu proot 和 Termux 都提供该路径。

手机默认 shell 按 `$SHELL`、Termux 的 `$PREFIX/bin/bash` / `$PREFIX/bin/sh`、`/bin/bash`、`/bin/sh`、`/system/bin/sh` 的顺序选择。截图会优先探测 Android 系统字体；Attach 在 `$XDG_RUNTIME_DIR` 不可用时回退到 `/tmp`，没有 `/tmp` 时使用 `$TMPDIR` 或 `$PREFIX/tmp`。

默认会话工作目录是进程启动目录，也可通过 `--cwd` 或每个会话的 `cwd` 指定。`terminal-use skills-dir` 会输出与可执行文件相邻的 `skills/terminal-use/SKILL.md` 所在目录。部署 Linux 二进制时，将仓库的 `skills/` 目录放在二进制旁边即可携带技能文件。

已实现的基础工具共 13 个：

`terminal_batch`、`terminal_click`、`terminal_create`、`terminal_destroy`、`terminal_list`、`terminal_press`、`terminal_read`、`terminal_reset`、`terminal_resize`、`terminal_screenshot`、`terminal_scroll`、`terminal_type`、`terminal_wait`。

工具名称、参数、默认值和上游 v0.2.1 JSON schema 保持不变。

### Keep-alive

`--keep-alive` 默认开启。开启后，仍在使用的交互式终端会保持存活，不会因为空闲清理或容量淘汰而消失，直到达到 50 个会话上限。这样可以稍后通过原会话 ID 回到同一个终端继续工作。`--keep-alive=false` 恢复空闲清理和 LRU 淘汰策略。命令会话仍可回收，显式 `exit`、`terminal_destroy` 和服务关闭始终有效。

常用参数包括 `--shell`、`--cwd`、`--cols`（默认 120）、`--rows`（默认 30）、`--scrollback`（默认 5000）、`--login` 和 `--keep-alive`。

Windows 默认 shell 是 `powershell.exe`。Linux 默认 shell 按 `$SHELL`、`/bin/bash`、`/bin/sh` 的顺序选择。显式 `--shell` 或每会话 `shell` 优先级更高。Linux 的 `--login` 使用 `-l`，命令会话使用选定 shell 的 `-c`。

### Attach

`terminal_create` 会返回人类用户可执行的 Attach 命令。`terminal_list` 会为每个仍有监听器的交互式会话显示同一条保存的本地命令。Attach 使用数字会话 ID，标签只用于显示。

Windows 使用仅限当前进程账户的 Named Pipe：

```powershell
& 'C:\Tools\terminal-use\terminal-use.exe' attach 1 --socket '\\.\pipe\terminal-use-1234-1'
```

Linux 使用私有目录中的 Unix Domain Socket。目录为 `0700`，socket 为 `0600`，服务端和客户端都会校验对端 UID。默认目录是安全的 `$XDG_RUNTIME_DIR/terminal-use`，否则使用 `/tmp/terminal-use-<uid>`：

```sh
'/opt/terminal-use/terminal-use' attach 1 --socket '/run/user/1000/terminal-use/terminal-use-1234-1'
```

省略 `--socket` 会自动发现会话 socket。按 `Ctrl+]` 脱离，使用 `--resize` 让 Attach 终端尺寸覆盖会话尺寸。Linux 会通过 `SIGWINCH` 同步后续窗口变化。脱离不会关闭 PTY 或进程，之后可以使用同一命令重新连接并保留屏幕历史。服务停止、stdio EOF 或 HTTP 关闭会清理终端和 Attach endpoint。Linux stale socket 会在确认所有权和 inode 后清理。

### 13 个基础工具之外的 managed SSH

managed SSH 默认关闭。只有通过绝对路径传入配置时才会注册 `ssh_hosts`、`ssh_connect`、`ssh_list` 和 `ssh_disconnect`：

```sh
./terminal-use --ssh-config /etc/terminal-use/ssh-hosts.json \
  --ssh-open-config /etc/ssh/ssh_config \
  --ssh-credentials /etc/terminal-use/ssh-credentials.json
```

配置在启动时由管理员提供并严格解析。直接主机支持 `hostname`、`username`、`port`、`known_hosts_file` 和 `password`、`key`、`agent`、`interactive` 四种认证类型。自动密码认证使用单独的 credentials JSON，通过 Go SSH 客户端完成密码认证、远端 PTY、输出读取、输入转发、resize 和关闭清理。密码不会写入 argv、环境变量、终端描述或 MCP 返回值。密码认证要求 `automatic: true`、`password_ref` 和 `--ssh-credentials`。

key、agent 和 interactive 模式使用固定可执行文件与参数启动 OpenSSH，并通过 managed session 和 Attach Hub 管理生命周期。它们在 MCP 返回中保持 `connecting`，直到后续终端输出或 Attach 观察到可信的连接信号。`ssh_disconnect` 只接受 managed SSH 创建的会话 ID。`ssh_config_alias` 只能使用管理员通过 `--ssh-open-config` 提供的绝对 OpenSSH 配置路径，不能把 managed JSON 当作 OpenSSH 配置。alias 连接仍强制严格 host key 校验、指定 `UserKnownHostsFile`、禁用全局 known_hosts 和 `UpdateHostKeys`。

每个 host 的 `server_alive_interval_seconds` 和 `server_alive_count_max` 默认值是 `30/3`。OpenSSH launcher 使用对应的 `ServerAliveInterval` 和 `ServerAliveCountMax` 参数。密码 host 的 Go SSH backend 使用 `keepalive@openssh.com` global request 做周期探测。interval 为 `0` 时禁用探测，count 为 `0` 时持续探测但不因连续失败主动断开，非零 count 达到连续失败阈值时关闭会话并清理资源。

示例：

```json
{
  "version": 1,
  "hosts": {
    "lab-password": {
      "hostname": "192.0.2.10",
      "port": 22,
      "username": "operator",
      "known_hosts_file": "/etc/terminal-use/known_hosts",
      "auth": {"type": "password", "password_ref": "lab-password", "automatic": true}
    },
    "lab-key": {
      "hostname": "192.0.2.11",
      "username": "operator",
      "known_hosts_file": "/etc/terminal-use/known_hosts",
      "auth": {"type": "key", "identity_file": "/home/operator/.ssh/id_ed25519"}
    }
  }
}
```

### stdio

Windows：

```json
{"mcpServers":{"terminal-use":{"command":"C:\\Tools\\terminal-use\\terminal-use.exe","args":["--cwd","C:\\work"]}}}
```

Linux：

```json
{"mcpServers":{"terminal-use":{"command":"/opt/terminal-use/terminal-use","args":["--cwd","/home/me/work"]}}}
```

### Streamable HTTP

HTTP 默认监听回环地址，并且必须设置非空 `TERMINAL_USE_HTTP_TOKEN`：

```sh
export TERMINAL_USE_HTTP_TOKEN="<long random secret>"
./terminal-use --transport http --listen 127.0.0.1:8765
```

端点是 `http://127.0.0.1:8765/mcp`。`POST`、流式 `GET` 和 `DELETE` 都要求 `Authorization: Bearer <token>`。令牌不会记录，也不会传入子 shell。`Host` 必须匹配监听地址或 `--http-trusted-host`，浏览器 `Origin` 必须匹配 `--http-trusted-origin`。请求体超过 4 MiB 返回 `413`，并发 POST 超过 32 返回 `429`。远程部署应在 loopback 后方配置 HTTPS 反向代理。

令牌拥有运行服务账户的全部权限，同一令牌下的客户端共享一个信任域。HTTP 客户端可以在创建新的 MCP 会话后继续访问已有终端 ID，因为终端存在于服务进程中。

### 截图和 shell 行为

`terminal_screenshot` 返回 PNG，单张最多覆盖 200,000 个单元格。Windows 使用 `%WINDIR%\\Fonts\\msyh.ttc` 作为中文回退字体。Linux 会探测 Noto Sans CJK、Noto Serif CJK、WenQuanYi、Droid Sans Fallback 和 AR PL UMing。没有 CJK 字体时仍返回有效 PNG，缺失字形不会影响 `terminal_read` 返回原始字符。

命令会话结束后仍可读取最终屏幕，`terminal_reset` 配合 `hardReset: true` 可以再次运行命令。交互式 shell 退出后会被标记为 tombstone，并在下一次工具调用时报告退出信息和最后屏幕，再按需要重新创建。Attach frame 和每个订阅者队列均限制为 1 MiB，慢客户端会被断开。

### 验证范围和限制

已记录的 Windows 验证已在 `windows/amd64` 真机（Go `1.27.3`）完成：`go vet ./...`、`internal/*` 与 `WINDOWS/amd64/src/...` 全量测试（含加固后的 `TestProductStdioSessions`、`TestProductWSLVim`、跨独立客户端共享会话的 `TestHTTPSharedSessionKeepAlive`、连续 3 次稳定性连测和 `TestPerformNoOutputAndContinuousTimeout`）、双层竞态检测（`CGO_ENABLED=1 P2_TEST_RACE_EXE=1 go test -race -count=1 ./...`，全仓 0 DATA RACE；仅 `internal/ssh/password_client_test.go` 因 `<-term.Activity()` 可能错过先到达的广播在整轮并发中出现一次 2s 超时，单独 `-race` 重跑 0.04s 通过）、`WINDOWS/amd64/scripts/package-release.ps1` 打包，以及 `PRODUCT_RELEASE_DIR` 下的 `TestPackagedRelease`、`TestHTTPTransport` 与 `TestHTTPSharedSessionKeepAlive` 均已通过。同时已交叉验证 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 的 vet 与 `internal/ssh`、`internal/mcp` 测试编译。已记录的 Linux 验证覆盖原生 PTY、shell、Attach、MCP、HTTP、截图和关闭路径，包含 `linux/amd64` 与 `linux/arm64` 构建；`linux/arm64` 上运行了 `go test ./...` 和 Linux 端到端冒烟测试。Android/arm64 手机目标也已在当前手机上通过同一套端到端冒烟测试（5 组 104 项）。自动密码认证已通过隔离 SSH 服务和真实 Windows OpenSSH 远端的组件联测，覆盖正确密码、错误密码、host key 拒绝、远端命令输出、会话保持、resize 和清理。

仍未完成或未记录的验证包括 Windows 下的 `--ssh-credentials` 自动密码凭据文件 NTFS ACL 校验（当前按契约显式返回 `ErrUnsupportedPlatform`）、`TestProductNestedSSH` 双端点嵌套 SSH 验收、key/agent 模式的远程端到端验收、MFA/keyboard-interactive 专门流程、自动重连、不同 Linux 发行版和旧内核、没有 CJK 字体的发行版组合，以及物理链路异常和多系统账户场景。interactive alias 已通过授权 Windows OpenSSH 远端组件联测。server-alive 已验证真实 OpenSSH argv、空闲保持、后续命令读取和回包黑洞触发的失败阈值清理。`go test -race ./...` 需要测试工具链支持 CGO，产品构建仍可使用 `CGO_ENABLED=0`。

## English documentation

`terminal-use-go` is a Go MCP server for real terminal sessions on Windows amd64 and native Linux amd64/arm64. Agents can create sessions, type, press keys, wait for output, read the screen, resize, reset, and take screenshots. A human can attach to the same session and continue working in the original terminal.

The project preserves the upstream [terminal-use](https://github.com/computer-agent-labs/terminal-use) v0.2.1 contract (`df3a3d4531dbb63ece50ce534a5044bcca017c68`), including the 13 base tool names, arguments, defaults, and embedded `tools.json`. The runtime is a self-contained Go binary with no Node.js or CGO requirement.

### Supported platforms

- Windows amd64 with ConPTY, PowerShell, CMD, WSL, local SSH, and Windows Named Pipe Attach.
- Linux amd64/arm64 with native Unix PTY, POSIX shells, and Unix Domain Socket Attach.
- Android arm64 (phone): Go's Android target reusing the Linux PTY/Attach/SSH implementation, with Termux/Android shell and CJK-font defaults.

`WINDOWS/amd64/scripts/package-release.ps1` builds `terminal-use-<version>-windows-amd64.zip`. Linux is built from source with the standard Go toolchain; `linux/scripts/build.sh [amd64|arm64]` writes the binary into the matching architecture's `bin/`. Go 1.27.3 is required by the current `go.mod`.

The source tree separates platform implementations from the shared engine:

- `WINDOWS/amd64/src/` holds the Windows/amd64 implementation and entrypoint; `WINDOWS/amd64/scripts/` holds release scripts.
- `linux/common/src/` holds the implementation shared by amd64 and arm64; `linux/amd64/src/` and `linux/arm64/src/` hold only architecture-specific overrides.
- `ANDROID/arm64/src/` holds the phone target and Android defaults; `ANDROID/arm64/scripts/` holds phone build and packaging scripts.
- `internal/` holds cross-platform code; `internal/platform/` selects the implementation for the target OS.
- Each `*/bin/` and `*/dist/` directory holds only that target's binary or release archive and is ignored by git by default.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o linux/arm64/bin/terminal-use-linux-arm64 ./linux/common/src/cmd/terminal-use
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o WINDOWS/amd64/bin/terminal-use.exe ./WINDOWS/amd64/src/cmd/terminal-use
ANDROID/arm64/scripts/build.sh
```

### Phone (Android arm64)

`ANDROID/arm64/scripts/build.sh` builds `ANDROID/arm64/bin/terminal-use-android-arm64` with Go's native Android target. It requires `/system/bin/linker64`, which both the current DSH Ubuntu proot and Termux provide.

The phone default shell prefers `$SHELL`, then Termux's `$PREFIX/bin/bash` / `$PREFIX/bin/sh`, `/bin/bash`, `/bin/sh`, and `/system/bin/sh`. Screenshots probe Android system CJK fonts first. Attach falls back to `/tmp`, then `$TMPDIR` or `$PREFIX/tmp`, when `$XDG_RUNTIME_DIR` is unusable.

### Base tools and keep-alive

The 13 base tools are `terminal_batch`, `terminal_click`, `terminal_create`, `terminal_destroy`, `terminal_list`, `terminal_press`, `terminal_read`, `terminal_reset`, `terminal_resize`, `terminal_screenshot`, `terminal_scroll`, `terminal_type`, and `terminal_wait`. Their names, arguments, defaults, and upstream v0.2.1 JSON schema remain unchanged.

`--keep-alive` is enabled by default. Live interactive sessions survive idle cleanup and capacity eviction up to the 50-session limit, so the user can return to the same session ID later. `--keep-alive=false` restores idle cleanup and LRU eviction. Explicit `exit`, `terminal_destroy`, and server shutdown still close sessions.

The default shell is `powershell.exe` on Windows. Linux selects `$SHELL`, then `/bin/bash`, then `/bin/sh`. An explicit `--shell` or per-session `shell` takes precedence. Linux `--login` uses `-l`, and command sessions run the supplied command through the selected shell with `-c`.

### Attach

`terminal_create` returns an attach command, and `terminal_list` shows the recorded command for every live interactive session with an active listener. Windows uses a Named Pipe restricted to the process account. Linux uses a private Unix Domain Socket directory with mode `0700`, socket mode `0600`, and peer UID checks. `Ctrl+]` detaches. `--resize` enables terminal size override, and Linux propagates later window changes through `SIGWINCH`. Detaching leaves the PTY and process running, so the same command can reconnect with the process state and screen history intact.

### Managed SSH

Managed SSH is optional and enabled only with an absolute configuration path. It adds `ssh_hosts`, `ssh_connect`, `ssh_list`, and `ssh_disconnect` to the 13 base tools.

Direct hosts support `hostname`, `username`, `port`, `known_hosts_file`, and `password`, `key`, `agent`, or `interactive` authentication. Automatic password authentication is implemented through a separate administrator-owned credentials JSON and the Go SSH client. It performs strict known_hosts verification, remote PTY setup, input/output forwarding, resize, and cleanup. Password material is kept out of argv, environment variables, terminal descriptors, and MCP results. Password hosts require `automatic: true`, `password_ref`, and `--ssh-credentials`.

Key, agent, and interactive modes use a fixed OpenSSH executable and argv under the managed session and Attach Hub lifecycle. Their MCP result remains `connecting` until a later terminal output or Attach observation provides a trusted connection signal. `ssh_disconnect` accepts only managed SSH session IDs. An `ssh_config_alias` host is enabled only when the administrator supplies `--ssh-open-config` with an absolute OpenSSH configuration path. The managed JSON path and OpenSSH path are separate, so the managed JSON is never passed to `ssh -F`. Alias launches continue to enforce strict host key checking, the configured `UserKnownHostsFile`, disabled global known hosts, and disabled `UpdateHostKeys`.

Each host defaults to `server_alive_interval_seconds` `30` and `server_alive_count_max` `3`. The OpenSSH launcher passes these values as `ServerAliveInterval` and `ServerAliveCountMax`. The Go SSH password backend sends periodic `keepalive@openssh.com` global requests. An interval of `0` disables probes. A count of `0` keeps probing without an automatic disconnect threshold. A nonzero count closes and cleans up the session after that many consecutive failed probes.

### stdio, HTTP, and screenshots

Use `./terminal-use --transport http --listen 127.0.0.1:8765` with a non-empty `TERMINAL_USE_HTTP_TOKEN` for Streamable HTTP. Every `POST`, streaming `GET`, and `DELETE` requires a bearer token. The token is never logged or passed to spawned shells. Host and Origin allow-lists are enforced, bodies over 4 MiB return `413`, and more than 32 concurrent POSTs return `429`. The token grants the server account’s rights within one shared trust domain.

Screenshots return valid PNG data and support platform font fallback. Windows checks `%WINDIR%\\Fonts\\msyh.ttc`. Linux checks common Noto Sans CJK, Noto Serif CJK, WenQuanYi, Droid Sans Fallback, and AR PL UMing paths. If no CJK font exists, the PNG remains valid while missing glyphs may appear blank. `terminal_read` still returns the exact characters.

### Verification scope and limitations

Recorded Windows verification on a native `windows/amd64` host (Go `1.27.3`) passed `go vet ./...`, all `internal/*` and `WINDOWS/amd64/src/...` tests (including the hardened `TestProductStdioSessions`, `TestProductWSLVim`, cross-client `TestHTTPSharedSessionKeepAlive`, 3 consecutive stability runs, and 3 consecutive runs of `TestPerformNoOutputAndContinuousTimeout`), dual-layer race detection (`CGO_ENABLED=1 P2_TEST_RACE_EXE=1 go test -race -count=1 ./...`, 0 data races across the repo; `internal/ssh/password_client_test.go` timed out once waiting on `<-term.Activity()` after output may have rotated the channel, then passed in 0.04s under `-race`), release packaging via `WINDOWS/amd64/scripts/package-release.ps1`, and `TestPackagedRelease`, `TestHTTPTransport`, plus `TestHTTPSharedSessionKeepAlive` against the packaged folder. Cross-checks for `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` vet and test compilation (`internal/ssh` and `internal/mcp`) also passed. Recorded Linux verification covers native PTY, shell, Attach, MCP, HTTP, screenshots, and shutdown, together with `linux/amd64` and `linux/arm64` builds. On `linux/arm64`, `go test ./...` and the Linux end-to-end smoke test were run. The Android/arm64 phone target also passed the same end-to-end smoke test on the current phone (5 groups, 104 checks). Automatic password authentication has been exercised against an isolated SSH service and a real Windows OpenSSH component test, covering correct and incorrect passwords, host-key rejection, remote command output, session persistence, resize, and cleanup.

Recorded gaps include Windows NTFS ACL validation for `--ssh-credentials` (currently returns `ErrUnsupportedPlatform` by contract), `TestProductNestedSSH` (requires two authorized SSH endpoints), remote end-to-end tests for key and agent modes, dedicated MFA or keyboard-interactive flows, automatic reconnect, multiple Linux distributions and older kernels, no-CJK-font environments, physical-link failure modes, and physical multi-account scenarios. Interactive alias has been exercised against an authorized Windows OpenSSH component. Server-alive has been verified through the real OpenSSH argv, idle session retention, subsequent command output, and cleanup after a response black hole. `go test -race ./...` requires CGO support in the test toolchain, while product builds remain available with `CGO_ENABLED=0`.
