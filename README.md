# terminal-use-go

Release 0.2.1-go.1 for Windows amd64. Tested on Windows 11 (build 26200, amd64),
Go 1.27.3, Windows PowerShell, CMD, WSL2 Rocky Linux 9.8.

A Windows MCP server that drives a real terminal: a ConPTY running PowerShell,
CMD, WSL, or an interactive SSH session. Agents create sessions, type, wait for
output, read the screen, and take screenshots; a human can attach to the same
session from their own console.

This is a Go reimplementation of [terminal-use](https://github.com/computer-agent-labs/terminal-use)
v0.2.1 (`df3a3d4531dbb63ece50ce534a5044bcca017c68`), Windows-only by design:
ConPTY, PowerShell, CMD, Windows named-pipe attach, and entry into WSL or an
authorized SSH host. Native Linux/macOS hosts are out of scope.

## Run the packaged build

Unzip `terminal-use-<version>-windows-amd64.zip`, then run from any directory
(quote paths that contain spaces):

```
"C:\Tools\terminal-use\terminal-use.exe" --version
"C:\Tools\terminal-use\terminal-use.exe" skills-dir
```

Only the exe and the bundled `skills\` folder are needed; Go and Node.js are
not required at runtime. The server keeps its working directory as the default
session `cwd` unless `--cwd` or a per-session `cwd` is given.

## Build from source

```
go build ./cmd/terminal-use
```

The binary is self-contained (no CGO). Copy `skills\` next to it to ship the
bundled agent skill; `terminal-use.exe skills-dir` prints that directory.

## Tools

`terminal_batch`, `terminal_click`, `terminal_create`, `terminal_destroy`,
`terminal_list`, `terminal_press`, `terminal_read`, `terminal_reset`,
`terminal_resize`, `terminal_screenshot`, `terminal_scroll`, `terminal_type`,
`terminal_wait`. Tool names, arguments, and defaults follow the upstream
v0.2.1 contract; the JSON schema is embedded in the binary.

## stdio (local client)

Add to the MCP client configuration (paths are examples):

```json
{
  "mcpServers": {
    "terminal-use": {
      "command": "C:\\Tools\\terminal-use\\terminal-use.exe",
      "args": ["--cwd", "C:\\work"]
    }
  }
}
```

Useful flags: `--shell`, `--cwd`, `--cols` (default 120), `--rows` (default 30),
`--scrollback` (default 5000), `--login`.

## Attach (human user, same Windows account)

`terminal_create` returns a command such as:

```
& C:\Tools\terminal-use\terminal-use.exe attach 1 --socket \\.\pipe\terminal-use-1234-1
```

Press `Ctrl+]` to detach. `--resize` makes your console size override the
session size. The pipe follows the session ID across shell restarts. Attach is
limited to the Windows account running the server; a pipe from another account
or machine is refused.

## Streamable HTTP (authenticated remote access)

```
set TERMINAL_USE_HTTP_TOKEN=<long random secret>
terminal-use.exe --transport http --listen 127.0.0.1:8765
```

- The endpoint is `http://127.0.0.1:8765/mcp`; HTTP listens on loopback by
  default. A missing or blank `TERMINAL_USE_HTTP_TOKEN` makes startup fail.
- Every request (`POST`, streaming `GET`, `DELETE`) requires
  `Authorization: Bearer <token>`. The token is never passed to spawned shells
  and is never logged.
- `Host` must match the listen address or a host given with
  `--http-trusted-host`; a browser `Origin`, when present, must match
  `--http-trusted-origin`. Requests over 4 MiB are rejected with `413`, and more
  than 32 concurrent POSTs with `429`.
- Remote deployments should terminate HTTPS in a reverse proxy that forwards to
  this loopback backend and passes the agreed `Host`, the `Authorization`
  header, and streaming responses through.
- The token grants the same rights as the Windows account running the server:
  one trust domain, no per-user separation.

Client configuration (verified with the MCP Go SDK client and with `curl`):

```json
{
  "mcpServers": {
    "terminal-use-remote": {
      "type": "http",
      "url": "https://terminal.example.com/mcp",
      "headers": { "Authorization": "Bearer ${TERMINAL_USE_HTTP_TOKEN}" }
    }
  }
}
```

Manual check of an running server (`--listen 127.0.0.1:8765` used below);
`200` proves the token, `401` means missing or wrong credentials:

```
curl.exe -i -H "Authorization: Bearer %TERMINAL_USE_HTTP_TOKEN%" ^
  -H "Content-Type: application/json" ^
  -H "Accept: application/json, text/event-stream" ^
  --data "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"clientInfo\":{\"name\":\"curl\",\"version\":\"1\"}}}" ^
  http://127.0.0.1:8765/mcp
```

Rejection diagnostics (the body never echoes the token or terminal text):

| Status | Cause |
| --- | --- |
| `401` | missing, malformed, or wrong bearer token |
| `403` | `Host` not in the allow-list, or an unlisted `Origin` |
| `413` | request body over 4 MiB |
| `429` | more than 32 concurrent POST requests |
| `400` / `415` | malformed JSON-RPC, missing session ID, or wrong `Content-Type`/`Accept` |

Sessions live in the server process: an authenticated client that reconnects
with a new MCP session can keep using an existing terminal ID. Stopping the
server closes its terminals and named pipes.

## Screenshots

`terminal_screenshot` inlines a PNG up to 2 MiB. Larger images are written to
`%TEMP%\terminal-use-*.png` and the response gives the path; pass `filePath` to
choose the file yourself. A screenshot covers at most 200,000 cells. Click
preview images use `%TEMP%\terminal-use-click-preview-*.png`.

## Windows Shell semantics

Interactive shells report completion by silence, not by process exit: a
`terminal_wait` without `pattern` on a plain PowerShell prompt may return while
a long command is still running. Prefer `pattern` (or `terminal_wait` until
`quiet` inside WSL/SSH) when the result matters. Command sessions created with
`command` do exit, and their final screen stays readable; input, clicks, scroll,
resize, and batch calls on an exited command return a tool error, while reads,
screenshots, waits, and `terminal_reset` with `hardReset: true` keep working. An
interactive shell that exits is tombstoned and auto-respawned on the next tool
call, which returns a tool error describing the exit and the last screen.

## Common tool errors

| Message | Meaning |
| --- | --- |
| `Unknown sessionId N` | never created, or destroyed; call `terminal_list` |
| `Session N ("label")'s shell exited (exit code N) ... fresh shell` | the shell died between calls; input was not sent, re-issue it |
| `Session N ran ... exited (exit code N)` | command sessions stay exited; hard reset reruns |
| `the foreground program has not enabled mouse tracking` | click requires a TUI with mouse mode |
| `Nothing to scroll` | no alternate screen or mouse mode; use `terminal_read` pages |
| `Error in terminal_wait: ...` | invalid pattern or timeouts; check the JSON schema |

## Limits

- One snapshot may cover at most 1,000,000 cells; one screenshot at most
  200,000 cells. Larger requests fail instead of truncating silently.
- Attach frames and per-subscriber queues are bounded at 1 MiB; a slow attach
  client is disconnected so the PTY and other clients keep flowing.

## Verification scope

Local Windows 11 acceptance covers stdio and HTTP tools, PowerShell/CMD,
WSL/Vim, loopback SSH (including a two-hop chain), attach, and authentication
rejection paths. Real remote hosts, hostile networks, and a second physical
Windows account are not yet covered by evidence; see `workdocs/audits/`.
