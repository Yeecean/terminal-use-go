#!/usr/bin/env python3
"""Linux acceptance smoke test for shared interactive terminal keep-alive.

The test uses real PTYs, two independent interactive sessions, stdio and HTTP
MCP transports, and two separate HTTP MCP client sessions. It validates the
locally executable attach commands reported by terminal_list, verifies process
PID, shell variables and working directory across detach/reconnect, and checks
explicit exit, destroy and server-shutdown cleanup.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import re
import secrets
import shlex
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import traceback
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable

sys.dont_write_bytecode = True


def load_smoke_helpers() -> Any:
    helper_path = Path(__file__).with_name("linux-e2e-smoke.py")
    spec = importlib.util.spec_from_file_location("terminal_use_linux_e2e_smoke", helper_path)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load helper module {helper_path}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


helpers = load_smoke_helpers()
HttpClient = helpers.HttpClient
LogCollector = helpers.LogCollector
PtyProcess = helpers.PtyProcess
SmokeFailure = helpers.SmokeFailure
StdioClient = helpers.StdioClient
TOKEN_ENV = helpers.TOKEN_ENV
decode_output = helpers.decode_output
parse_pid = helpers.parse_pid
parse_session_id = helpers.parse_session_id
proc_alive = helpers.proc_alive
require = helpers.require
require_tool_ok = helpers.require_tool_ok
terminate_group = helpers.terminate_group
wait_until = helpers.wait_until

EXPECTED_TOOL_COUNT = 13


@dataclass
class Config:
    binary: Path
    copied_binary: Path
    repo: Path
    work: Path
    shell: str
    runtime_stdio: Path
    runtime_http: Path
    timeout: float
    groups: set[str]


@dataclass
class GroupResult:
    name: str
    ok: bool = True
    error: str = ""
    traceback: str = ""
    steps: list[dict[str, Any]] = field(default_factory=list)


class Checks:
    def __init__(self, result: GroupResult) -> None:
        self.result = result

    def check(self, condition: bool, name: str, detail: Any = None) -> None:
        if condition:
            self.result.steps.append({"name": name, "ok": True, "detail": ""})
            print(f"  [PASS] {name}", flush=True)
            return
        text = "" if detail is None else str(detail)
        self.result.steps.append({"name": name, "ok": False, "detail": text})
        print(f"  [FAIL] {name}: {text}", flush=True)
        raise SmokeFailure(f"{name}: {text}")


def runtime_env(runtime_dir: Path, shell: str, token: str | None = None) -> dict[str, str]:
    env = os.environ.copy()
    env["XDG_RUNTIME_DIR"] = str(runtime_dir)
    env["SHELL"] = shell
    env["TERM"] = "xterm-256color"
    if token is None:
        env.pop(TOKEN_ENV, None)
    else:
        env[TOKEN_ENV] = token
    return env


def call_tool_text(client: Any, name: str, arguments: dict[str, Any], label: str) -> str:
    text, _ = require_tool_ok(client.call_tool(name, arguments), label)
    return text


def term_wait(client: Any, session_id: int, pattern: str, timeout: float, label: str) -> str:
    ms = min(10000, max(1000, int(timeout * 1000)))
    text = call_tool_text(
        client,
        "terminal_wait",
        {"sessionId": session_id, "pattern": re.escape(pattern), "timeoutMs": ms},
        label,
    )
    require(
        "matched" in text and "Timed out" not in text and "shell exited" not in text.lower(),
        f"{label}: expected pattern {pattern!r} to match",
        text,
    )
    return text


def read_screen(client: Any, session_id: int, rows: int = 100) -> str:
    return call_tool_text(
        client,
        "terminal_read",
        {"sessionId": session_id, "rows": rows, "cursor": False},
        f"read session {session_id}",
    )


def create_session(
    client: Any,
    label: str,
    cwd: Path,
    shell: str,
    timeout: float,
) -> tuple[int, int, str]:
    created = call_tool_text(
        client,
        "terminal_create",
        {"label": label, "cwd": str(cwd.resolve()), "shell": shell, "cols": 140, "rows": 30},
        f"create session {label}",
    )
    session_id = parse_session_id(created)
    pid = parse_pid(created)
    require(proc_alive(pid), "created session process is alive", (session_id, pid))
    return session_id, pid, created


def state_expected(marker: str, pid: int, value: str, subdir: Path) -> str:
    return f"{marker} pid={pid} var={value} cwd={subdir.resolve()}"


def set_state(
    client: Any,
    session_id: int,
    pid: int,
    marker: str,
    value: str,
    subdir: Path,
    timeout: float,
) -> str:
    command = (
        f"export SHARED_SMOKE_VAR={shlex.quote(value)}; "
        f"cd {shlex.quote(str(subdir.resolve()))} && "
        f"printf '{marker} pid=%s var=%s cwd=%s\\n' "
        f"\"$$\" \"$SHARED_SMOKE_VAR\" \"$PWD\""
    )
    call_tool_text(
        client,
        "terminal_type",
        {"sessionId": session_id, "text": command + "\n"},
        f"set state in session {session_id}",
    )
    prefix = f"{marker} pid={pid}"
    term_wait(client, session_id, prefix, timeout, f"wait for state {marker}")
    expected = state_expected(marker, pid, value, subdir)
    screen = read_screen(client, session_id)
    require(expected in screen, f"state marker {marker} contains pid, variable and cwd", screen)
    return expected


def state_check_command(marker: str) -> str:
    return (
        f"printf '{marker} pid=%s var=%s cwd=%s\\n' "
        f"\"$$\" \"$SHARED_SMOKE_VAR\" \"$PWD\""
    )


def verify_state_mcp(
    client: Any,
    session_id: int,
    pid: int,
    marker: str,
    value: str,
    subdir: Path,
    timeout: float,
) -> str:
    call_tool_text(
        client,
        "terminal_type",
        {"sessionId": session_id, "text": state_check_command(marker) + "\n"},
        f"verify state in session {session_id}",
    )
    prefix = f"{marker} pid={pid}"
    term_wait(client, session_id, prefix, timeout, f"wait for verification {marker}")
    expected = state_expected(marker, pid, value, subdir)
    screen = read_screen(client, session_id)
    require(expected in screen, f"verification {marker} preserved pid, variable and cwd", screen)
    return expected


def session_blocks(list_text: str) -> dict[int, list[str]]:
    blocks: dict[int, list[str]] = {}
    current: int | None = None
    for raw_line in list_text.splitlines():
        if re.match(r"^\d+\s+(?:live session|tombstoned)", raw_line.strip()):
            current = None
            continue
        match = re.match(r"^\s*\[(\d+)(?:\]|\s|\()", raw_line)
        if match:
            current = int(match.group(1))
            blocks.setdefault(current, [])
        if current is not None:
            blocks[current].append(raw_line)
    return blocks


def resolve_candidate(path: str) -> Path | None:
    try:
        return Path(path).resolve()
    except OSError:
        return None


def parse_attach_command(
    block: list[str],
    session_id: int,
    binary: Path,
) -> tuple[list[str], str]:
    candidates: list[str] = []
    joined = "\n".join(block)
    for raw_line in block:
        stripped = raw_line.strip()
        if not stripped:
            continue
        candidates.append(stripped)
        candidates.append(stripped.strip("`"))
        if stripped.startswith(("- ", "* ")):
            candidates.append(stripped[2:].strip())
        if ":" in stripped:
            prefix, remainder = stripped.split(":", 1)
            if "attach" in prefix.lower() or prefix.lower().strip() in {"command", "attach command"}:
                candidates.append(remainder.strip().strip("`"))
    candidates.extend(re.findall(r"`([^`]+)`", joined))

    for candidate in candidates:
        if "attach" not in candidate:
            continue
        try:
            tokens = shlex.split(candidate, posix=True)
        except ValueError:
            continue
        for index in range(1, len(tokens) - 1):
            if tokens[index] != "attach":
                continue
            try:
                parsed_id = int(tokens[index + 1])
            except (IndexError, ValueError):
                continue
            if parsed_id != session_id:
                continue
            executable = resolve_candidate(tokens[index - 1])
            if executable != binary.resolve():
                continue
            socket_path: str | None = None
            end = 0
            for cursor in range(index + 2, len(tokens)):
                if tokens[cursor] == "--socket" and cursor + 1 < len(tokens):
                    socket_path = tokens[cursor + 1]
                    end = cursor + 2
                    break
                if tokens[cursor].startswith("--socket="):
                    socket_path = tokens[cursor].split("=", 1)[1]
                    end = cursor + 1
                    break
            if socket_path and Path(socket_path).is_absolute() and end:
                return tokens[index - 1 : end], socket_path
    raise SmokeFailure(
        f"terminal_list block for session {session_id} has no executable POSIX attach command:\n{joined}"
    )


def validate_private_socket(checks: Checks, socket_path: str, label: str) -> None:
    path = Path(socket_path)
    info = os.lstat(path)
    parent = os.lstat(path.parent)
    checks.check(stat.S_ISSOCK(info.st_mode), f"{label}: attach endpoint is a Unix socket", info)
    checks.check(stat.S_IMODE(info.st_mode) == 0o600, f"{label}: socket mode is 0600", oct(info.st_mode))
    checks.check(info.st_uid == os.getuid(), f"{label}: socket is owned by current uid", info.st_uid)
    checks.check(stat.S_ISDIR(parent.st_mode), f"{label}: socket parent is a directory", parent)
    checks.check(stat.S_IMODE(parent.st_mode) == 0o700, f"{label}: socket parent mode is 0700", oct(parent.st_mode))
    checks.check(parent.st_uid == os.getuid(), f"{label}: socket parent is owned by current uid", parent.st_uid)


def list_attach_commands(
    checks: Checks,
    client: Any,
    binary: Path,
    expected: dict[int, str],
    label: str,
) -> tuple[str, dict[int, list[str]], dict[int, str]]:
    listed = call_tool_text(client, "terminal_list", {}, f"{label}: terminal_list")
    blocks = session_blocks(listed)
    commands: dict[int, list[str]] = {}
    sockets: dict[int, str] = {}
    for session_id, session_label in expected.items():
        checks.check(session_id in blocks, f"{label}: list includes session {session_id}", listed)
        block_text = "\n".join(blocks[session_id])
        checks.check(
            session_label in block_text,
            f"{label}: list associates label {session_label!r} with session {session_id}",
            block_text,
        )
        tokens, socket_path = parse_attach_command(blocks[session_id], session_id, binary)
        checks.check(
            resolve_candidate(tokens[0]) == binary.resolve(),
            f"{label}: session {session_id} attach command uses the copied executable",
            tokens,
        )
        validate_private_socket(checks, socket_path, f"{label} session {session_id}")
        commands[session_id] = tokens
        sockets[session_id] = socket_path
    return listed, commands, sockets


def wait_socket_removed(socket_path: str, timeout: float, label: str) -> None:
    wait_until(lambda: not os.path.lexists(socket_path), timeout, f"{label}: socket removed")


def runtime_entries(runtime_dir: Path) -> list[str]:
    attach_dir = runtime_dir / "terminal-use"
    if not attach_dir.exists():
        return []
    return sorted(path.name for path in attach_dir.iterdir())


def wait_runtime_empty(runtime_dir: Path, timeout: float, label: str) -> None:
    wait_until(lambda: not runtime_entries(runtime_dir), timeout, f"{label}: attach sockets remain")


def attach_banner(session_id: int) -> bytes:
    return f"attached to session {session_id}".encode()


def assert_attach_reconnected(
    checks: Checks,
    tokens: list[str],
    session_id: int,
    attach_cwd: Path,
    env: dict[str, str],
    replay_prefixes: list[str],
    timeout: float,
) -> PtyProcess:
    attach = PtyProcess(tokens, 140, 30, attach_cwd, env=env)
    try:
        attach.wait_for(
            lambda data: attach_banner(session_id) in data
            and all(prefix.encode() in data for prefix in replay_prefixes),
            timeout,
            "attach banner and replayed state",
        )
    except Exception:
        attach.close()
        raise
    checks.check(True, f"real PTY attach reconnects to session {session_id} with replayed state")
    return attach


def detach_attach(checks: Checks, attach: PtyProcess, socket_path: str, session_id: int) -> None:
    attach.write(b"\x1d")
    code = attach.wait_exit(8)
    try:
        checks.check(code == 0, f"Ctrl+] detaches session {session_id} cleanly", code)
        checks.check(os.path.lexists(socket_path), f"session {session_id} socket remains after detach", socket_path)
    finally:
        attach.close()


def verify_list_schema(checks: Checks, tools_response: dict[str, Any], fixture_path: Path) -> None:
    require("error" not in tools_response, "tools/list failed", tools_response)
    tools = tools_response.get("result", {}).get("tools", [])
    fixture = json.loads(fixture_path.read_text(encoding="utf-8"))
    expected_tools = fixture["toolsList"]["tools"]
    checks.check(
        len(tools) == EXPECTED_TOOL_COUNT,
        "tools/list still exposes exactly 13 tools",
        len(tools),
    )
    actual_by_name = {tool.get("name"): tool for tool in tools}
    expected_by_name = {tool["name"]: tool for tool in expected_tools}
    checks.check(
        set(actual_by_name) == set(expected_by_name),
        "tool names remain unchanged",
        sorted(actual_by_name),
    )
    mismatches = []
    for name in sorted(expected_by_name):
        actual = actual_by_name.get(name, {})
        expected = expected_by_name[name]
        for key in ("inputSchema", "annotations"):
            if actual.get(key) != expected.get(key):
                mismatches.append(f"{name}.{key}")
    checks.check(not mismatches, "tool schemas and annotations match the upstream contract", mismatches)


def run_cli_switch_checks(config: Config, checks: Checks) -> None:
    help_result = subprocess.run(
        [str(config.copied_binary), "--help"],
        cwd=str(config.work),
        env=runtime_env(config.runtime_stdio, config.shell),
        capture_output=True,
        timeout=8,
        check=False,
    )
    help_text = decode_output(help_result.stdout) + decode_output(help_result.stderr)
    checks.check(help_result.returncode == 0, "--help exits 0", help_text)
    checks.check(
        re.search(r"(?is)keep-alive.{0,500}\(default true\)", help_text) is not None,
        "--help documents keep-alive with default true",
        help_text,
    )

    env = runtime_env(config.runtime_stdio, config.shell)
    client = StdioClient(config.copied_binary, ["--keep-alive=false"], config.work, env)
    try:
        client.initialize("shared-smoke-keep-alive-false")
        listed = call_tool_text(client, "terminal_list", {}, "list with --keep-alive=false")
        checks.check("No sessions" in listed, "--keep-alive=false startup is accepted", listed)
        client.close()
    except Exception:
        client.abort()
        raise


def run_stdio_group(config: Config, result: GroupResult) -> None:
    checks = Checks(result)
    run_cli_switch_checks(config, checks)

    nonce = secrets.token_hex(4)
    env = runtime_env(config.runtime_stdio, config.shell)
    client = StdioClient(
        config.copied_binary,
        ["--shell", config.shell, "--cols", "140", "--rows", "30"],
        config.work,
        env,
    )
    closed = False
    try:
        client.initialize("shared-smoke-stdio")
        tools_response = client.request("tools/list", {}, 20)
        verify_list_schema(
            checks,
            tools_response,
            config.repo / "tests/testdata/upstream/v0.2.1/tools-list.json",
        )

        cwd_a = config.work / f"cwd-a-{nonce}"
        cwd_b = config.work / f"cwd-b-{nonce}"
        sub_a = cwd_a / "sub-a"
        sub_b = cwd_b / "sub-b"
        for path in (cwd_a, cwd_b, sub_a, sub_b):
            path.mkdir(parents=True, exist_ok=True)
        attach_cwd = config.work / "attach client cwd"
        attach_cwd.mkdir(exist_ok=True)

        label_a = f"alpha-{nonce}"
        label_b = f"beta-{nonce}"
        sid_a, pid_a, _ = create_session(client, label_a, cwd_a, config.shell, config.timeout)
        sid_b, pid_b, _ = create_session(client, label_b, cwd_b, config.shell, config.timeout)
        checks.check(sid_a != sid_b and pid_a != pid_b, "two interactive sessions have distinct ids and pids")

        var_a = f"ALPHA_{nonce}"
        var_b = f"BETA_{nonce}"
        state_a = set_state(client, sid_a, pid_a, f"STATE_A_{nonce}", var_a, sub_a, config.timeout)
        state_b = set_state(client, sid_b, pid_b, f"STATE_B_{nonce}", var_b, sub_b, config.timeout)
        checks.check(
            f"pid={pid_a}" in state_a and f"pid={pid_b}" in state_b,
            "shell $$ matches each session pid",
            (state_a, state_b),
        )

        _listed, commands, sockets = list_attach_commands(
            checks,
            client,
            config.copied_binary,
            {sid_a: label_a, sid_b: label_b},
            "stdio",
        )
        checks.check(
            sockets[sid_a] != sockets[sid_b],
            "two interactive sessions expose distinct attach endpoints",
            sockets,
        )

        initial_prefix = f"STATE_A_{nonce} pid={pid_a}"
        first_attach = assert_attach_reconnected(
            checks,
            commands[sid_a],
            sid_a,
            attach_cwd,
            env,
            [initial_prefix],
            config.timeout,
        )
        first_marker = f"ATTACH_IN_{nonce}"
        first_attach.write((state_check_command(first_marker) + "\r").encode())
        first_attach.wait_for(
            lambda data: f"{first_marker} pid={pid_a}".encode() in data,
            config.timeout,
            "attach input output",
        )
        first_expected = state_expected(first_marker, pid_a, var_a, sub_a)
        term_wait(client, sid_a, f"{first_marker} pid={pid_a}", config.timeout, "wait for attach input via MCP")
        checks.check(
            first_expected in read_screen(client, sid_a),
            "real PTY attach input reaches the live shell and retains its state",
        )
        detach_attach(checks, first_attach, sockets[sid_a], sid_a)
        checks.check(proc_alive(pid_a), "shell process survives real PTY detach")

        detached_marker = f"AFTER_DETACH_{nonce}"
        detached_expected = verify_state_mcp(
            client,
            sid_a,
            pid_a,
            detached_marker,
            var_a,
            sub_a,
            config.timeout,
        )
        checks.check(detached_expected in read_screen(client, sid_a), "detached shell remains driveable via MCP")

        reconnect_prefix = f"{detached_marker} pid={pid_a}"
        reconnected = assert_attach_reconnected(
            checks,
            commands[sid_a],
            sid_a,
            attach_cwd,
            env,
            [initial_prefix, reconnect_prefix],
            config.timeout,
        )
        reconnect_marker = f"RECONNECT_{nonce}"
        reconnected.write((state_check_command(reconnect_marker) + "\r").encode())
        reconnect_prefix = f"{reconnect_marker} pid={pid_a}"
        reconnected.wait_for(
            lambda data: reconnect_prefix.encode() in data,
            config.timeout,
            "reconnected attach command output",
        )
        reconnect_expected = state_expected(reconnect_marker, pid_a, var_a, sub_a)
        term_wait(client, sid_a, reconnect_prefix, config.timeout, "wait for reconnect check via MCP")
        reconnect_screen = read_screen(client, sid_a)
        checks.check(
            reconnect_expected in reconnect_screen,
            "reconnection preserves original pid, shell variable and working directory",
            reconnect_screen,
        )
        detach_attach(checks, reconnected, sockets[sid_a], sid_a)
        checks.check(proc_alive(pid_a), "reconnected session remains alive after second detach")

        b_marker = f"ISOLATED_B_{nonce}"
        verify_state_mcp(client, sid_b, pid_b, b_marker, var_b, sub_b, config.timeout)
        screen_b = read_screen(client, sid_b)
        screen_a = read_screen(client, sid_a)
        checks.check(
            f"{b_marker} pid={pid_b}" in screen_b,
            "second session retains its own pid, variable and working directory",
            screen_b,
        )
        checks.check(
            reconnect_marker not in screen_b,
            "first session input never appears in the second session",
            screen_b,
        )
        checks.check(
            b_marker not in screen_a,
            "second session input never appears in the first session",
            screen_a,
        )
        checks.check(proc_alive(pid_a) and proc_alive(pid_b), "both sessions remain alive before explicit cleanup")

        call_tool_text(
            client,
            "terminal_type",
            {"sessionId": sid_a, "text": "exit 0\n"},
            "explicit exit in first session",
        )
        wait_until(lambda: not proc_alive(pid_a), 8, "first shell exits after explicit exit")
        checks.check(proc_alive(pid_b), "explicit exit does not affect the other session")
        checks.check(True, "explicit shell exit is not suppressed by keep-alive")

        call_tool_text(client, "terminal_destroy", {"sessionId": sid_b}, "destroy second session")
        wait_until(lambda: not proc_alive(pid_b), 8, "destroyed shell process exits")
        wait_socket_removed(sockets[sid_b], 8, f"session {sid_b}")
        checks.check(
            os.path.lexists(sockets[sid_a]),
            "destroying the second session does not remove the first session's attach endpoint",
            sockets[sid_a],
        )
        call_tool_text(client, "terminal_destroy", {"sessionId": sid_a}, "destroy exited first session")
        wait_socket_removed(sockets[sid_a], 8, f"session {sid_a}")
        wait_runtime_empty(config.runtime_stdio, 8, "stdio explicit cleanup")
        checks.check(True, "explicit destroy removes both sessions and their attach sockets")

        shutdown_cwd = config.work / f"cwd-shutdown-{nonce}"
        shutdown_cwd.mkdir()
        sid_c, pid_c, _ = create_session(client, f"shutdown-{nonce}", shutdown_cwd, config.shell, config.timeout)
        shutdown_marker = f"SHUTDOWN_{nonce}"
        set_state(client, sid_c, pid_c, shutdown_marker, f"CLOSE_{nonce}", shutdown_cwd, config.timeout)
        _listed_c, commands_c, sockets_c = list_attach_commands(
            checks,
            client,
            config.copied_binary,
            {sid_c: f"shutdown-{nonce}"},
            "stdio shutdown",
        )
        shutdown_attach = assert_attach_reconnected(
            checks,
            commands_c[sid_c],
            sid_c,
            attach_cwd,
            env,
            [f"{shutdown_marker} pid={pid_c}"],
            config.timeout,
        )
        try:
            client.close(expect_clean=True)
            closed = True
            attach_code = shutdown_attach.wait_exit(10)
            checks.check(attach_code == 0, "stdio EOF detaches an active attach client cleanly", attach_code)
        finally:
            shutdown_attach.close()
        wait_until(lambda: not proc_alive(pid_c), 8, "stdio shutdown reaps remaining shell")
        wait_socket_removed(sockets_c[sid_c], 8, "stdio shutdown session")
        wait_runtime_empty(config.runtime_stdio, 8, "stdio EOF shutdown")
        checks.check(True, "stdio EOF shutdown reaps the PTY process and removes attach state")
    finally:
        if not closed:
            client.abort()


def wait_http_exit(proc: subprocess.Popen[Any], timeout: float) -> int:
    try:
        return proc.wait(timeout=timeout)
    except subprocess.TimeoutExpired as exc:
        raise SmokeFailure(f"HTTP server did not exit within {timeout:.0f}s") from exc


def run_http_group(config: Config, result: GroupResult) -> None:
    checks = Checks(result)
    nonce = secrets.token_hex(4)
    token = "shared-smoke-" + secrets.token_hex(16)
    env = runtime_env(config.runtime_http, config.shell, token)
    proc = subprocess.Popen(
        [
            str(config.copied_binary),
            "--transport",
            "http",
            "--listen",
            "127.0.0.1:0",
            "--shell",
            config.shell,
            "--cols",
            "140",
            "--rows",
            "30",
        ],
        cwd=str(config.work),
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        start_new_session=True,
    )
    stderr = LogCollector(proc.stderr)
    live_attaches: list[PtyProcess] = []
    try:
        match = stderr.wait_regex(r'\baddr=("?)([^\s"]+)\1', 12)
        port = int(match.group(2).rsplit(":", 1)[1])
        checks.check(port > 0, "HTTP server starts on an ephemeral loopback port", port)

        client_a = HttpClient(port, token, f"shared-smoke-a-{nonce}")
        client_b = HttpClient(port, token, f"shared-smoke-b-{nonce}")
        client_a.initialize()
        client_b.initialize()
        checks.check(
            bool(client_a.session_id)
            and bool(client_b.session_id)
            and client_a.session_id != client_b.session_id,
            "two HTTP MCP clients establish independent MCP sessions",
            (client_a.session_id, client_b.session_id),
        )

        cwd_primary = config.work / f"http-primary-{nonce}"
        cwd_secondary = config.work / f"http-secondary-{nonce}"
        primary = cwd_primary / "state"
        cwd_primary.mkdir()
        cwd_secondary.mkdir()
        primary.mkdir()
        label_primary = f"http-primary-{nonce}"
        label_secondary = f"http-secondary-{nonce}"
        sid_primary, pid_primary, _ = create_session(
            client_a,
            label_primary,
            cwd_primary,
            config.shell,
            config.timeout,
        )
        sid_secondary, pid_secondary, _ = create_session(
            client_a,
            label_secondary,
            cwd_secondary,
            config.shell,
            config.timeout,
        )
        checks.check(pid_primary != pid_secondary, "HTTP interactive sessions have distinct pids")

        var_primary = f"HTTP_SHARED_{nonce}"
        initial_marker = f"HTTP_STATE_{nonce}"
        set_state(
            client_a,
            sid_primary,
            pid_primary,
            initial_marker,
            var_primary,
            primary,
            config.timeout,
        )

        _listed, commands, sockets = list_attach_commands(
            checks,
            client_b,
            config.copied_binary,
            {sid_primary: label_primary, sid_secondary: label_secondary},
            "HTTP client B",
        )
        checks.check(
            sockets[sid_primary] != sockets[sid_secondary],
            "HTTP list exposes distinct attach commands for both interactive sessions",
            sockets,
        )

        from_b_marker = f"HTTP_FROM_B_{nonce}"
        from_b_expected = verify_state_mcp(
            client_b,
            sid_primary,
            pid_primary,
            from_b_marker,
            var_primary,
            primary,
            config.timeout,
        )
        checks.check(
            from_b_expected in read_screen(client_a, sid_primary),
            "a command issued by HTTP client B is visible to HTTP client A",
        )

        call_tool_text(
            client_b,
            "terminal_destroy",
            {"sessionId": sid_secondary},
            "destroy HTTP session from second client",
        )
        wait_until(lambda: not proc_alive(pid_secondary), 8, "HTTP second-client destroy reaps process")
        wait_socket_removed(sockets[sid_secondary], 8, "HTTP second session")
        checks.check(proc_alive(pid_primary), "cross-client destroy leaves the other HTTP session alive")
        remaining = session_blocks(call_tool_text(client_a, "terminal_list", {}, "list after HTTP destroy"))
        checks.check(
            sid_secondary not in remaining and sid_primary in remaining,
            "HTTP client A observes cross-client destroy without losing its other session",
            sorted(remaining),
        )

        attach_cwd = config.work / "http attach cwd"
        attach_cwd.mkdir()
        attach = assert_attach_reconnected(
            checks,
            commands[sid_primary],
            sid_primary,
            attach_cwd,
            env,
            [f"{from_b_marker} pid={pid_primary}"],
            config.timeout,
        )
        live_attaches.append(attach)
        checks.check(
            f"{initial_marker} pid={pid_primary}" in decode_output(bytes(attach.output)),
            "HTTP attach replays state created through the other MCP client",
        )

        proc.send_signal(signal.SIGTERM)
        code = wait_http_exit(proc, 12)
        checks.check(code == 0, "HTTP server handles SIGTERM and exits 0", code)
        attach_code = attach.wait_exit(10)
        checks.check(attach_code == 0, "HTTP shutdown disconnects an active attach client cleanly", attach_code)
        wait_until(lambda: not proc_alive(pid_primary), 8, "HTTP shutdown reaps remaining shell")
        wait_socket_removed(sockets[sid_primary], 8, "HTTP remaining session")
        wait_runtime_empty(config.runtime_http, 8, "HTTP SIGTERM shutdown")
        checks.check(True, "HTTP service shutdown reaps live PTYs, sockets and attach clients")
        checks.check(token not in stderr.text, "HTTP stderr omits the bearer token")
    finally:
        for attach in live_attaches:
            attach.close()
        terminate_group(proc)


GROUPS: list[tuple[str, Callable[[Config, GroupResult], None]]] = [
    ("stdio", run_stdio_group),
    ("http", run_http_group),
]


def prepare_workspace(args: argparse.Namespace) -> tuple[Config, tempfile.TemporaryDirectory[str]]:
    binary = Path(args.binary).expanduser().resolve()
    repo = Path(args.repo).expanduser().resolve()
    require(binary.is_file(), f"binary not found: {binary}")
    require(os.access(binary, os.X_OK), f"binary is not executable: {binary}")
    require(
        (repo / "tests/testdata/upstream/v0.2.1/tools-list.json").is_file(),
        f"upstream schema fixture is missing under {repo}",
    )
    shell = shutil.which("bash") or shutil.which("sh")
    require(shell is not None, "Linux smoke test requires bash or sh on PATH")

    temporary = tempfile.TemporaryDirectory(prefix="terminal-use-shared-smoke-")
    work = Path(temporary.name)
    copied_dir = work / "bin dir with space and ' quote"
    copied_dir.mkdir()
    copied = copied_dir / "terminal-use"
    shutil.copyfile(binary, copied)
    copied.chmod(0o755)
    runtime_stdio = work / "runtime stdio with ' quote"
    runtime_http = work / "runtime http with ' quote"
    for runtime_dir in (runtime_stdio, runtime_http):
        runtime_dir.mkdir(mode=0o700)
        runtime_dir.chmod(0o700)

    config = Config(
        binary=binary,
        copied_binary=copied,
        repo=repo,
        work=work,
        shell=shell,
        runtime_stdio=runtime_stdio,
        runtime_http=runtime_http,
        timeout=args.timeout,
        groups=set(args.groups.split(",")) if args.groups else {name for name, _ in GROUPS},
    )
    return config, temporary


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, help="Linux terminal-use executable")
    parser.add_argument("--repo", default=".", help="terminal-use-go repository root")
    parser.add_argument("--timeout", type=float, default=15.0, help="per-operation wait timeout")
    parser.add_argument(
        "--groups",
        default="",
        help="comma-separated subset: stdio,http",
    )
    parser.add_argument("--report", help="write JSON summary to this path")
    parser.add_argument("--keep-workdir", action="store_true", help="keep temporary files for inspection")
    args = parser.parse_args()

    if args.groups:
        requested = {item.strip() for item in args.groups.split(",") if item.strip()}
        valid = {name for name, _ in GROUPS}
        if requested - valid:
            parser.error(f"unknown groups: {sorted(requested - valid)}")

    started = time.time()
    try:
        config, temporary = prepare_workspace(args)
    except Exception as exc:
        print(f"[FAIL] setup: {exc}", file=sys.stderr)
        return 2

    results: list[GroupResult] = []
    try:
        print(f"binary: {config.binary}")
        print(f"repo:   {config.repo}")
        print(f"work:   {config.work}")
        for name, function in GROUPS:
            if name not in config.groups:
                continue
            print(f"\n=== {name} ===", flush=True)
            group = GroupResult(name=name)
            began = time.time()
            try:
                function(config, group)
            except Exception as exc:
                group.ok = False
                group.error = str(exc)
                group.traceback = traceback.format_exc()
                print(f"  [FAIL] {name}: {exc}", file=sys.stderr)
            else:
                print(f"  [PASS] group {name} ({time.time() - began:.1f}s)", flush=True)
            results.append(group)
    finally:
        if args.keep_workdir:
            print(f"kept workdir: {config.work}")
            temporary.cleanup = lambda: None  # type: ignore[assignment]
        else:
            temporary.cleanup()

    passed = sum(result.ok for result in results)
    failed = len(results) - passed
    summary = {
        "generatedAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "durationSeconds": round(time.time() - started, 3),
        "binary": str(config.binary),
        "repo": str(config.repo),
        "platform": {
            "sys": sys.platform,
            "machine": os.uname().machine,
            "uid": os.getuid(),
        },
        "passedGroups": passed,
        "failedGroups": failed,
        "groups": [
            {
                "name": group.name,
                "ok": group.ok,
                "error": group.error,
                "traceback": group.traceback,
                "steps": group.steps,
            }
            for group in results
        ],
    }
    if args.report:
        Path(args.report).write_text(
            json.dumps(summary, ensure_ascii=False, indent=2) + "\n",
            encoding="utf-8",
        )
        print(f"\nreport: {args.report}")
    print(f"\nSUMMARY: {passed} group(s) passed, {failed} failed")
    for group in results:
        suffix = f": {group.error}" if group.error else ""
        print(f"  {'PASS' if group.ok else 'FAIL'} {group.name}{suffix}")
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
