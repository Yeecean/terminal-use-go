# terminal-use-go

MCP server that drives real terminal sessions on Windows amd64 and native Linux
amd64. Agents create sessions, type, press keys, wait for output, read the
screen, resize, reset, and take screenshots. A human can attach to the same
session in their own terminal.

The implementation preserves the upstream
[terminal-use](https://github.com/computer-agent-labs/terminal-use) v0.2.1
contract (`df3a3d4531dbb63ece50ce534a5044bcca017c68`), including the 13 tool
names, arguments, defaults, and embedded `tools.json`. It is a self-contained
Go binary with no Node.js or CGO requirement at runtime.

Platform support:

- Windows amd64: ConPTY, PowerShell, CMD, WSL, local SSH, and Windows Named Pipe
  attach.
- Linux amd64: Unix PTY, POSIX shells (`$SHELL`, falling back to `/bin/bash`
  then `/bin/sh`), and Unix Domain Socket attach.

The existing `terminal-use-<version>-windows-amd64.zip` remains the packaged
Windows release. Linux is built from source with the standard Go toolchain.

## Build from source

Go 1.27.3 is required for the current `go.mod`.

```sh
go build ./cmd/terminal-use
CGO_ENABLED=0 go build ./cmd/terminal-use
```

The binary keeps the working directory as the default session `cwd` unless
`--cwd` or a per-session `cwd` is supplied. `terminal-use skills-dir` prints the
bundled skill directory when `skills/terminal-use/SKILL.md` exists next to the
executable. Copy the repository's `skills/` directory next to a deployed Linux
binary to include it.

Verification commands:

```sh
go vet ./...
go test -race ./...
```

The race detector requires CGO in the test toolchain. Product builds remain
available with `CGO_ENABLED=0`.

## Tools

`terminal_batch`, `terminal_click`, `terminal_create`, `terminal_destroy`,
`terminal_list`, `terminal_press`, `terminal_read`, `terminal_reset`,
`terminal_resize`, `terminal_screenshot`, `terminal_scroll`, `terminal_type`,
`terminal_wait`.

Tool names, arguments, defaults, and the upstream v0.2.1 JSON schema remain
unchanged.

### Optional managed SSH tools

Managed SSH is disabled unless the server is started with an absolute
configuration path:

```sh
./terminal-use --ssh-config /etc/terminal-use/ssh-hosts.json
```

With a valid configuration, the server appends `ssh_hosts`, `ssh_connect`,
`ssh_list`, and `ssh_disconnect` to the existing 13 tools. The configuration
is administrator-owned JSON and is loaded only at startup. It accepts direct
hosts with `hostname`, `username`, `port`, `known_hosts_file`, and one of the
`key`, `agent`, or `interactive` authentication modes. Password entries are
listed but `ssh_connect` returns `unsupported_auth` for them in this batch.

Example without real credentials:

```json
{
  "version": 1,
  "hosts": {
    "lab-key": {
      "hostname": "192.0.2.10",
      "username": "operator",
      "known_hosts_file": "/etc/terminal-use/known_hosts",
      "auth": {"type": "key", "identity_file": "/home/operator/.ssh/id_ed25519"}
    },
    "lab-manual": {
      "hostname": "192.0.2.11",
      "username": "operator",
      "known_hosts_file": "/etc/terminal-use/known_hosts",
      "auth": {"type": "interactive"}
    }
  }
}
```

`ssh_connect` creates a managed interactive SSH session through the shared
session manager and Attach Hub. It reports `connecting` until a later batch
provides a trusted connection signal; it never fabricates `connected`. Use the
returned attach command and the existing terminal tools for interaction.
`ssh_disconnect` only accepts session IDs created by the managed SSH layer.

## stdio (local client)

Windows example:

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

Linux example:

```json
{
  "mcpServers": {
    "terminal-use": {
      "command": "/opt/terminal-use/terminal-use",
      "args": ["--cwd", "/home/me/work"]
    }
  }
}
```

Useful flags: `--shell`, `--cwd`, `--cols` (default 120), `--rows` (default 30),
`--scrollback` (default 5000), `--login`, `--keep-alive` (default `true`).
Keep-alive protects live interactive shells from idle cleanup and capacity
eviction up to the 50-session limit; `--keep-alive=false` restores the legacy
idle and LRU policy. Command sessions remain reclaimable.

On Windows, the default shell is `powershell.exe`. On Linux, the default shell
is the executable named by `$SHELL`, then `/bin/bash`, then `/bin/sh`. An
explicit `--shell` or per-session `shell` takes precedence. On Linux,
`--login` starts the shell with `-l`; command sessions execute the supplied
command through the selected shell with `-c`.

## Attach (human user)

`terminal_create` returns a ready-to-run command for the human user.
`terminal_list` also prints the exact saved local attach command beside every
live interactive session:

```text
[1 ("dev-server")] 120x30 pid=1234 shell=/bin/bash cwd=/work theme=dark idle=0s
    attach for the human user (a POSIX shell): '/opt/terminal-use/terminal-use' attach 1 --socket '/run/user/1000/terminal-use/terminal-use-1234-1'
```

The optional `label` is shown with the numeric ID for identification. Labels
are display-only and may be duplicated; attach commands always target the
numeric session ID and its recorded listener path. Command sessions,
tombstoned IDs, and sessions without an active listener do not receive an
attach command. `terminal_list` is read-only and never starts, probes, or
cleans attach endpoints.

Windows uses a Named Pipe restricted to the process account:

```powershell
& 'C:\Tools\terminal-use\terminal-use.exe' attach 1 --socket '\\.\pipe\terminal-use-1234-1'
```

Linux uses a Unix Domain Socket in a private `0700` directory
(`$XDG_RUNTIME_DIR/terminal-use` when the runtime directory is secure, otherwise
`/tmp/terminal-use-<uid>`). The socket mode is `0600`, and both server and
client verify the peer UID:

```sh
'/opt/terminal-use/terminal-use' attach 1 --socket '/run/user/1000/terminal-use/terminal-use-1234-1'
```

Omit `--socket` to discover the live socket for the session. Press `Ctrl+]` to
detach. Pass `--resize` to make the attached console's size override the
session size; Linux propagates later window changes with `SIGWINCH`. Detaching
leaves the interactive PTY and its process running. Run the same listed
command again, or pass the recorded `--socket` path explicitly, to reconnect
with the process state and screen history intact. With keep-alive enabled,
interactive sessions are not removed by idle sweeps or capacity eviction.
Explicit `exit`, `terminal_destroy`, and server shutdown are never bypassed.

`terminal_destroy` removes the session and its attach endpoint. Stopping the
server, including stdio EOF or HTTP shutdown, closes all terminals and attach
endpoints. Stale Linux sockets are checked by ownership and inode before
cleanup.

## Streamable HTTP (authenticated remote access)

Linux:

```sh
export TERMINAL_USE_HTTP_TOKEN="<long random secret>"
./terminal-use --transport http --listen 127.0.0.1:8765
```

Windows PowerShell:

```powershell
$env:TERMINAL_USE_HTTP_TOKEN = "<long random secret>"
.\terminal-use.exe --transport http --listen 127.0.0.1:8765
```

The endpoint is `http://127.0.0.1:8765/mcp`. HTTP listens on loopback by
default, and a missing or blank `TERMINAL_USE_HTTP_TOKEN` makes startup fail.

- Every request (`POST`, streaming `GET`, `DELETE`) requires
  `Authorization: Bearer <token>`. The token is never logged and is never
  passed to spawned shells.
- `Host` must match the listen address or a host given with
  `--http-trusted-host`. A browser `Origin`, when present, must match
  `--http-trusted-origin`. Requests over 4 MiB are rejected with `413`, and more
  than 32 concurrent POSTs with `429`.
- Remote deployments should terminate HTTPS in a reverse proxy that forwards to
  this loopback backend, passes the agreed `Host` and `Authorization` header,
  and preserves streaming responses.
- The token grants the same rights as the account running the server. Windows
  permissions follow the running account; on Linux they follow the running
  UID. There is one trust domain and no per-user separation between clients
  sharing that token.

Client configuration:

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

Manual check with POSIX `curl`:

```sh
curl -i \
  -H "Authorization: Bearer $TERMINAL_USE_HTTP_TOKEN" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  --data '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}' \
  http://127.0.0.1:8765/mcp
```

Rejection diagnostics (responses never echo the token or terminal contents):

| Status | Cause |
| --- | --- |
| `401` | missing, malformed, or wrong bearer token |
| `403` | `Host` outside the allow-list or unlisted `Origin` |
| `413` | request body over 4 MiB |
| `429` | more than 32 concurrent POST requests |
| `400` / `415` | malformed JSON-RPC, missing session ID, or wrong content type |

Sessions live in the server process. An authenticated client reconnecting with
a new MCP session can keep using an existing terminal ID. Stopping the server
closes its terminals and attach endpoints.

## Screenshots

`terminal_screenshot` inlines a PNG up to 2 MiB. Larger images are written to a
temporary file (`%TEMP%\terminal-use-*.png` on Windows, the system temp
directory on Linux) and the response gives the path. Pass `filePath` to choose
the output file yourself. A screenshot covers at most 200,000 cells. Click
preview images use `terminal-use-click-preview-*.png`.

Windows checks `%WINDIR%\Fonts\msyh.ttc` as its Chinese fallback font. Linux
checks common Noto Sans CJK, Noto Serif CJK, WenQuanYi, Droid Sans Fallback,
and AR PL UMing paths. If no fallback font exists, screenshots still render and
return a valid PNG; CJK glyphs can appear missing while `terminal_read` still
returns the exact characters.

## Shell semantics

In an interactive shell session, a prompt or brief silence can precede command
completion. For reliable completion checks, use a unique `terminal_wait`
`pattern`, or run the program as a command session. On Windows, a plain
PowerShell shell wait without a pattern can return after output becomes quiet.

Command sessions run the supplied command through the selected shell, exit when
it finishes, and keep the final screen readable. Input, clicks, scroll,
resize, and batch operations on an exited command return a tool error. Reads,
screenshots, waits, and `terminal_reset` with `hardReset: true` remain
available; hard reset runs the command again. An interactive shell that exits
is tombstoned and auto-respawned on the next tool call, which reports the exit
and the last screen and drops the pending input.

## Common tool errors

| Message | Meaning |
| --- | --- |
| `Unknown sessionId N` | never created, or destroyed; call `terminal_list` |
| `Session N ("label")'s shell exited (exit code N) ... fresh shell` | the shell died between calls; input was dropped, re-issue it |
| `Session N ran ... exited (exit code N)` | command sessions stay exited; hard reset reruns |
| `the foreground program has not enabled mouse tracking` | click requires a TUI with mouse mode |
| `Nothing to scroll` | no alternate screen or mouse mode; use `terminal_read` pages |
| `Error in terminal_wait: ...` | invalid pattern or timeout parameters; check the JSON schema |

## Limits

- One snapshot may cover at most 1,000,000 cells; one screenshot at most
  200,000 cells. Larger requests fail instead of truncating silently.
- Attach frames and per-subscriber queues are bounded at 1 MiB. A slow attach
  client is disconnected so the PTY and other clients keep flowing.

## Verification scope

Windows release acceptance covers stdio and HTTP tools, PowerShell and CMD,
WSL and Vim, loopback SSH, attach, and authentication rejection paths. Linux
verification covers the native PTY, shell, attach, MCP, HTTP, screenshot, and
shutdown paths on `linux/amd64`, plus Windows cross-compilation and vet checks.
See `workdocs/building/` and `workdocs/audits/` for the commands and recorded
results. Windows true-host revalidation, remote hosts, hostile networks,
physical multi-account scenarios, and Linux cross-distribution coverage remain
outside the recorded evidence.
