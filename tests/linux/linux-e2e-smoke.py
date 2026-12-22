#!/usr/bin/env python3
"""Portable, repeatable Linux end-to-end smoke test for terminal-use-go.

Uses only the Python standard library. The script copies the candidate
binary into a temporary directory whose path contains spaces and a single
quote, then exercises real processes, PTYs, Unix sockets, stdio MCP, HTTP MCP,
process cleanup, and a small full-screen TUI.
"""

from __future__ import annotations

import argparse
import base64
import errno
import fcntl
import http.client
import json
import os
import pty
import queue
import re
import secrets
import select
import shlex
import shutil
import signal
import stat
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time
import traceback
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable


DEFAULT_PROTOCOL = "2025-06-18"
TOKEN_ENV = "TERMINAL_USE_HTTP_TOKEN"
EXPECTED_TOOLS = {
    "terminal_batch",
    "terminal_click",
    "terminal_create",
    "terminal_destroy",
    "terminal_list",
    "terminal_press",
    "terminal_read",
    "terminal_reset",
    "terminal_resize",
    "terminal_screenshot",
    "terminal_scroll",
    "terminal_type",
    "terminal_wait",
}


class SmokeFailure(AssertionError):
    pass


def require(condition: bool, message: str, detail: Any = None) -> None:
    if not condition:
        if detail is not None:
            message = f"{message}\nDETAIL: {detail}"
        raise SmokeFailure(message)


def wait_until(
    predicate: Callable[[], Any],
    timeout: float,
    description: str,
    interval: float = 0.05,
) -> Any:
    deadline = time.monotonic() + timeout
    last: Any = None
    while time.monotonic() < deadline:
        try:
            last = predicate()
            if last:
                return last
        except Exception as exc:  # polling helper
            last = exc
        time.sleep(interval)
    raise SmokeFailure(f"timed out after {timeout:.1f}s waiting for {description}; last={last!r}")


def decode_output(data: bytes) -> str:
    return data.decode("utf-8", "replace")


def png_dimensions(data: bytes) -> tuple[int, int]:
    require(len(data) >= 24, "PNG is shorter than its IHDR")
    require(data[:8] == b"\x89PNG\r\n\x1a\n", "bad PNG signature")
    require(data[12:16] == b"IHDR", "PNG lacks IHDR")
    return struct.unpack(">II", data[16:24])


def tool_result_text(message: dict[str, Any]) -> str:
    result = message.get("result")
    if not isinstance(result, dict):
        return ""
    parts = []
    for item in result.get("content") or []:
        if isinstance(item, dict) and item.get("type") == "text":
            parts.append(str(item.get("text", "")))
    return "\n".join(parts)


def tool_result_images(message: dict[str, Any]) -> list[tuple[str, bytes]]:
    result = message.get("result")
    if not isinstance(result, dict):
        return []
    images = []
    for item in result.get("content") or []:
        if isinstance(item, dict) and item.get("type") == "image":
            mime = str(item.get("mimeType", ""))
            try:
                raw = base64.b64decode(item.get("data", ""), validate=True)
            except Exception as exc:
                raise SmokeFailure(f"invalid base64 image: {exc}") from exc
            images.append((mime, raw))
    return images


def is_tool_error(message: dict[str, Any]) -> bool:
    if "error" in message:
        return True
    result = message.get("result")
    return isinstance(result, dict) and result.get("isError") is True


def require_tool_ok(message: dict[str, Any], label: str) -> tuple[str, list[tuple[str, bytes]]]:
    require("error" not in message, f"{label}: JSON-RPC error", message.get("error"))
    require(not is_tool_error(message), f"{label}: tool returned an error", tool_result_text(message))
    return tool_result_text(message), tool_result_images(message)


def require_tool_error(message: dict[str, Any], label: str) -> str:
    require(is_tool_error(message), f"{label}: expected a tool/protocol error", message)
    if "error" in message:
        return json.dumps(message["error"], ensure_ascii=False)
    return tool_result_text(message)


class LogCollector:
    def __init__(self, stream: Any) -> None:
        self.lines: list[str] = []
        self._lock = threading.Lock()
        self._thread = threading.Thread(target=self._run, args=(stream,), daemon=True)
        self._thread.start()

    def _run(self, stream: Any) -> None:
        try:
            for raw in iter(stream.readline, b""):
                line = decode_output(raw)
                with self._lock:
                    self.lines.append(line)
        except Exception as exc:
            with self._lock:
                self.lines.append(f"<stderr reader failed: {exc}>\n")

    @property
    def text(self) -> str:
        with self._lock:
            return "".join(self.lines)

    def wait_regex(self, pattern: str, timeout: float) -> re.Match[str]:
        compiled = re.compile(pattern)

        def match() -> re.Match[str] | None:
            return compiled.search(self.text)

        return wait_until(match, timeout, f"stderr pattern {pattern!r}")


def terminate_group(proc: subprocess.Popen[Any], timeout: float = 5.0) -> None:
    if proc.poll() is None:
        try:
            os.killpg(proc.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            proc.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                pass
    for stream in (proc.stdin, proc.stdout, proc.stderr):
        if stream is not None:
            try:
                stream.close()
            except Exception:
                pass


class StdioClient:
    def __init__(
        self,
        binary: Path,
        args: list[str],
        cwd: Path,
        env: dict[str, str],
    ) -> None:
        self.proc = subprocess.Popen(
            [str(binary), *args],
            cwd=str(cwd),
            env=env,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            bufsize=0,
            start_new_session=True,
        )
        assert self.proc.stdin and self.proc.stdout and self.proc.stderr
        self.stderr = LogCollector(self.proc.stderr)
        self.messages: queue.Queue[dict[str, Any]] = queue.Queue()
        self.protocol_errors: list[str] = []
        self.notifications: list[dict[str, Any]] = []
        self._write_lock = threading.Lock()
        self._next_id = 1
        self._reader = threading.Thread(target=self._read_stdout, daemon=True)
        self._reader.start()

    def _read_stdout(self) -> None:
        assert self.proc.stdout
        try:
            for raw in iter(self.proc.stdout.readline, b""):
                line = raw.strip()
                if not line:
                    continue
                try:
                    message = json.loads(line)
                except Exception as exc:
                    self.protocol_errors.append(f"invalid stdout JSON {line[:200]!r}: {exc}")
                    continue
                self.messages.put(message)
        except Exception as exc:
            self.protocol_errors.append(f"stdout reader failed: {exc}")

    def _send(self, message: dict[str, Any]) -> None:
        payload = json.dumps(message, separators=(",", ":")).encode("utf-8") + b"\n"
        with self._write_lock:
            assert self.proc.stdin
            self.proc.stdin.write(payload)
            self.proc.stdin.flush()

    def notify(self, method: str, params: dict[str, Any] | None = None) -> None:
        message: dict[str, Any] = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            message["params"] = params
        self._send(message)

    def request(
        self,
        method: str,
        params: dict[str, Any] | None,
        timeout: float = 30.0,
    ) -> dict[str, Any]:
        request_id = self._next_id
        self._next_id += 1
        message: dict[str, Any] = {"jsonrpc": "2.0", "id": request_id, "method": method}
        if params is not None:
            message["params"] = params
        self._send(message)
        deadline = time.monotonic() + timeout
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise SmokeFailure(
                    f"timed out waiting for stdio response to {method} (id={request_id}); "
                    f"stderr={self.stderr.text[-2000:]}"
                )
            try:
                incoming = self.messages.get(timeout=min(0.25, remaining))
            except queue.Empty:
                if self.proc.poll() is not None:
                    raise SmokeFailure(
                        f"stdio server exited with {self.proc.returncode} while waiting for {method}; "
                        f"stderr={self.stderr.text[-2000:]}"
                    )
                continue
            if incoming.get("id") == request_id:
                return incoming
            if "method" in incoming and "id" in incoming:
                self._send(
                    {
                        "jsonrpc": "2.0",
                        "id": incoming["id"],
                        "error": {"code": -32601, "message": "client does not implement server requests"},
                    }
                )
            else:
                self.notifications.append(incoming)

    def initialize(self, name: str) -> dict[str, Any]:
        response = self.request(
            "initialize",
            {
                "protocolVersion": DEFAULT_PROTOCOL,
                "capabilities": {},
                "clientInfo": {"name": name, "version": "1.0"},
            },
            20.0,
        )
        require("error" not in response, "initialize failed", response)
        self.notify("notifications/initialized", {})
        return response

    def call_tool(
        self,
        name: str,
        arguments: dict[str, Any],
        timeout: float = 45.0,
    ) -> dict[str, Any]:
        return self.request("tools/call", {"name": name, "arguments": arguments}, timeout)

    def close(self, expect_clean: bool = True) -> int:
        if self.proc.poll() is None:
            assert self.proc.stdin
            try:
                self.proc.stdin.close()
            except Exception:
                pass
            try:
                self.proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                terminate_group(self.proc)
        code = self.proc.returncode if self.proc.returncode is not None else -1
        for stream in (self.proc.stdout, self.proc.stderr):
            if stream is not None:
                try:
                    stream.close()
                except Exception:
                    pass
        if expect_clean:
            require(code == 0, f"stdio server exited with {code}", self.stderr.text[-4000:])
            require(not self.protocol_errors, "stdio stdout was not clean JSON-RPC", self.protocol_errors)
        return code

    def abort(self) -> None:
        terminate_group(self.proc)


class HttpClient:
    def __init__(
        self,
        port: int,
        token: str,
        name: str,
        protocol: str = DEFAULT_PROTOCOL,
    ) -> None:
        self.port = port
        self.token = token
        self.name = name
        self.protocol = protocol
        self.session_id: str | None = None
        self._next_id = 1
        self.notifications: list[dict[str, Any]] = []

    def raw(
        self,
        method: str,
        path: str = "/mcp",
        headers: dict[str, str] | None = None,
        body: bytes | None = None,
        timeout: float = 30.0,
    ) -> tuple[int, dict[str, str], bytes]:
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=timeout)
        try:
            conn.request(method, path, body=body, headers=headers or {})
            response = conn.getresponse()
            data = response.read()
            lowered = {k.lower(): v for k, v in response.getheaders()}
            return response.status, lowered, data
        finally:
            conn.close()

    def request(
        self,
        method: str,
        params: dict[str, Any] | None,
        notify: bool = False,
        extra_headers: dict[str, str] | None = None,
        timeout: float = 45.0,
    ) -> dict[str, Any] | None:
        request_id: int | None = None
        message: dict[str, Any] = {"jsonrpc": "2.0", "method": method}
        if notify:
            if params is not None:
                message["params"] = params
        else:
            request_id = self._next_id
            self._next_id += 1
            message["id"] = request_id
            if params is not None:
                message["params"] = params
        headers = {
            "Authorization": f"Bearer {self.token}",
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        if self.protocol:
            headers["MCP-Protocol-Version"] = self.protocol
        if self.session_id:
            headers["Mcp-Session-Id"] = self.session_id
        if extra_headers:
            headers.update(extra_headers)
        status, response_headers, body = self.raw(
            "POST",
            headers=headers,
            body=json.dumps(message).encode("utf-8"),
            timeout=timeout,
        )
        if status not in (200, 202, 204):
            raise SmokeFailure(
                f"HTTP {method} failed with status {status}: {decode_output(body)[:1000]}"
            )
        if response_headers.get("mcp-session-id"):
            self.session_id = response_headers["mcp-session-id"]
        if notify or not body:
            return None
        content_type = response_headers.get("content-type", "").lower()
        candidates: list[dict[str, Any]] = []
        if "text/event-stream" in content_type:
            data_lines: list[str] = []
            for line in decode_output(body).splitlines() + [""]:
                if line.startswith("data:"):
                    data_lines.append(line[5:].lstrip())
                elif not line.strip() and data_lines:
                    payload = "\n".join(data_lines)
                    data_lines.clear()
                    obj = json.loads(payload)
                    if isinstance(obj, dict):
                        candidates.append(obj)
        else:
            obj = json.loads(decode_output(body))
            if isinstance(obj, list):
                candidates.extend(x for x in obj if isinstance(x, dict))
            elif isinstance(obj, dict):
                candidates.append(obj)
            else:
                raise SmokeFailure(f"unexpected HTTP JSON body: {obj!r}")
        if request_id is None:
            return None
        for candidate in candidates:
            if candidate.get("id") == request_id:
                return candidate
            if "method" in candidate:
                self.notifications.append(candidate)
        raise SmokeFailure(
            f"HTTP response did not contain JSON-RPC id {request_id}: {candidates!r}"
        )

    def initialize(self) -> dict[str, Any]:
        response = self.request(
            "initialize",
            {
                "protocolVersion": self.protocol,
                "capabilities": {},
                "clientInfo": {"name": self.name, "version": "1.0"},
            },
        )
        assert response is not None
        require("error" not in response, "HTTP initialize failed", response)
        self.request("notifications/initialized", {}, notify=True)
        return response

    def call_tool(
        self,
        name: str,
        arguments: dict[str, Any],
        timeout: float = 45.0,
        extra_headers: dict[str, str] | None = None,
    ) -> dict[str, Any]:
        response = self.request(
            "tools/call",
            {"name": name, "arguments": arguments},
            timeout=timeout,
            extra_headers=extra_headers,
        )
        assert response is not None
        return response


def raw_http(
    port: int,
    method: str,
    headers: dict[str, str],
    body: bytes | None = None,
    timeout: float = 10.0,
) -> tuple[int, dict[str, str], bytes]:
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
    try:
        conn.request(method, "/mcp", body=body, headers=headers)
        response = conn.getresponse()
        data = response.read()
        return response.status, {k.lower(): v for k, v in response.getheaders()}, data
    finally:
        conn.close()


def set_winsize(fd: int, cols: int, rows: int) -> None:
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


class PtyProcess:
    def __init__(
        self,
        argv: list[str],
        cols: int,
        rows: int,
        cwd: Path,
        env: dict[str, str] | None = None,
    ) -> None:
        self.master, slave = pty.openpty()
        set_winsize(slave, cols, rows)
        self.inspect_fd = os.dup(slave)
        self.baseline_lflags = termios.tcgetattr(self.inspect_fd)[3]
        self.output = bytearray()
        self._closed = False

        def child_setup() -> None:
            os.setsid()
            fcntl.ioctl(0, termios.TIOCSCTTY, 0)

        self.proc = subprocess.Popen(
            argv,
            cwd=str(cwd),
            env=env or os.environ.copy(),
            stdin=slave,
            stdout=slave,
            stderr=slave,
            close_fds=True,
            preexec_fn=child_setup,
        )
        os.close(slave)

    def pump(self, timeout: float = 0.05) -> bool:
        readable, _, _ = select.select([self.master], [], [], timeout)
        if not readable:
            return False
        try:
            chunk = os.read(self.master, 65536)
        except OSError as exc:
            if exc.errno in (errno.EIO, errno.EBADF):
                return False
            raise
        if not chunk:
            return False
        self.output.extend(chunk)
        if len(self.output) > 4 * 1024 * 1024:
            del self.output[: len(self.output) - 2 * 1024 * 1024]
        return True

    def wait_for(
        self,
        predicate: Callable[[bytes], bool],
        timeout: float,
        description: str,
    ) -> bytes:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            self.pump(0.05)
            if predicate(bytes(self.output)):
                return bytes(self.output)
            if self.proc.poll() is not None:
                while self.pump(0.01):
                    pass
                if predicate(bytes(self.output)):
                    return bytes(self.output)
                raise SmokeFailure(
                    f"PTY process exited with {self.proc.returncode} while waiting for {description}: "
                    f"{decode_output(bytes(self.output))[-3000:]}"
                )
        raise SmokeFailure(
            f"timed out waiting for PTY {description}: {decode_output(bytes(self.output))[-3000:]}"
        )

    def write(self, data: bytes) -> None:
        os.write(self.master, data)

    def resize(self, cols: int, rows: int, send_sigwinch: bool = True) -> None:
        set_winsize(self.master, cols, rows)
        if send_sigwinch and self.proc.poll() is None:
            try:
                os.kill(self.proc.pid, signal.SIGWINCH)
            except ProcessLookupError:
                pass

    def lflags(self) -> int:
        return termios.tcgetattr(self.inspect_fd)[3]

    def wait_exit(self, timeout: float) -> int:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            self.pump(0.05)
            if self.proc.poll() is not None:
                return self.proc.returncode
        raise SmokeFailure(
            f"PTY process did not exit in {timeout}s: {decode_output(bytes(self.output))[-2000:]}"
        )

    def close(self) -> None:
        if self._closed:
            return
        self._closed = True
        if self.proc.poll() is None:
            try:
                os.killpg(self.proc.pid, signal.SIGTERM)
                self.proc.wait(timeout=2)
            except Exception:
                try:
                    os.killpg(self.proc.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                try:
                    self.proc.wait(timeout=2)
                except Exception:
                    pass
        for fd in (self.master, self.inspect_fd):
            try:
                os.close(fd)
            except OSError:
                pass

    def __enter__(self) -> "PtyProcess":
        return self

    def __exit__(self, *_args: Any) -> None:
        self.close()


@dataclass
class CheckStep:
    name: str
    ok: bool
    detail: str = ""


@dataclass
class GroupResult:
    name: str
    ok: bool = True
    steps: list[CheckStep] = field(default_factory=list)
    error: str = ""
    traceback: str = ""


class GroupContext:
    def __init__(self, result: GroupResult) -> None:
        self.result = result

    def check(self, first: Any, second: Any, detail: Any = None) -> None:
        if isinstance(first, bool) and isinstance(second, str):
            condition, name = first, second
        elif isinstance(first, str) and isinstance(second, bool):
            name, condition = first, second
        else:
            raise TypeError(f"invalid check arguments: {first!r}, {second!r}")
        if condition:
            self.result.steps.append(CheckStep(name, True))
            print(f"  [PASS] {name}", flush=True)
            return
        text = "" if detail is None else str(detail)
        self.result.steps.append(CheckStep(name, False, text))
        print(f"  [FAIL] {name}: {text}", flush=True)
        raise SmokeFailure(f"{name}: {text}")

    def soft_check(self, first: Any, second: Any, detail: Any = None) -> bool:
        if isinstance(first, bool) and isinstance(second, str):
            condition, name = first, second
        elif isinstance(first, str) and isinstance(second, bool):
            name, condition = first, second
        else:
            raise TypeError(f"invalid check arguments: {first!r}, {second!r}")
        if condition:
            self.result.steps.append(CheckStep(name, True))
            print(f"  [PASS] {name}", flush=True)
            return True
        text = "" if detail is None else str(detail)
        self.result.steps.append(CheckStep(name, False, text))
        self.result.ok = False
        message = f"{name}: {text}"
        self.result.error = message if not self.result.error else f"{self.result.error}; {message}"
        print(f"  [FAIL] {name}: {text}", flush=True)
        return False

    def info(self, name: str, detail: Any = None) -> None:
        text = "" if detail is None else str(detail)
        self.result.steps.append(CheckStep(name, True, text))
        print(f"  [INFO] {name}{': ' + text if text else ''}", flush=True)


@dataclass
class RunConfig:
    binary: Path
    repo: Path
    work: Path
    copied_binary: Path
    timeout: float
    groups: set[str]
    bash_shell: str | None
    sh_shell: str
    runtime_dir: Path


def base_env(config: RunConfig) -> dict[str, str]:
    env = os.environ.copy()
    env["XDG_RUNTIME_DIR"] = str(config.runtime_dir)
    return env


def parse_pid(text: str) -> int:
    match = re.search(r"\bpid=(\d+)\b", text)
    require(match is not None, "session descriptor has no pid", text)
    assert match is not None
    return int(match.group(1))


def parse_session_id(text: str) -> int:
    match = re.search(r"(?:Created session|Destroyed session)\s+(\d+)\b", text)
    require(match is not None, "response has no session id", text)
    assert match is not None
    return int(match.group(1))


def proc_environ(pid: int) -> list[str]:
    raw = Path(f"/proc/{pid}/environ").read_bytes()
    return [item.decode("utf-8", "replace") for item in raw.split(b"\0") if item]


def proc_alive(pid: int) -> bool:
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True


def extract_attach_command(created: str, session_id: int) -> list[str]:
    candidates: list[str] = []
    for raw_line in created.splitlines():
        line = raw_line.strip()
        if not line or " attach " not in f" {line} ":
            continue
        if line.startswith("`") and line.endswith("`") and len(line) > 1:
            line = line[1:-1].strip()
        candidates.append(line)
    if not candidates:
        raise SmokeFailure(f"no POSIX attach command found in create response:\n{created}")
    failures: list[str] = []
    for line in candidates:
        try:
            tokens = shlex.split(line, posix=True)
        except ValueError as exc:
            failures.append(f"{line!r}: shlex failed: {exc}")
            continue
        for index, token in enumerate(tokens):
            if token != "attach" or index == 0 or index + 2 >= len(tokens):
                continue
            try:
                parsed_id = int(tokens[index + 1])
            except ValueError:
                continue
            if parsed_id != session_id:
                continue
            socket_path = None
            cursor = index + 2
            while cursor < len(tokens):
                token = tokens[cursor]
                if token == "--socket":
                    if cursor + 1 >= len(tokens):
                        failures.append(f"{line!r}: --socket has no value")
                        break
                    socket_path = tokens[cursor + 1]
                    break
                if token.startswith("--socket="):
                    socket_path = token.split("=", 1)[1]
                    break
                cursor += 1
            if socket_path:
                return tokens
        failures.append(f"{line!r}: tokens={tokens!r}")
    raise SmokeFailure(
        "attach line did not parse as `[exe] attach <id> --socket <posix-quoted path>`:\n"
        + "\n".join(failures or candidates)
    )


def find_socket_token(tokens: list[str]) -> str:
    for index, token in enumerate(tokens):
        if token == "--socket" and index + 1 < len(tokens):
            return tokens[index + 1]
        if token.startswith("--socket="):
            return token.split("=", 1)[1]
    raise SmokeFailure(f"no --socket in attach tokens: {tokens!r}")


def assert_private_socket(ctx: GroupContext, socket_path: str) -> None:
    path = Path(socket_path)
    ctx.check(f"attach socket is absolute: {socket_path}", path.is_absolute())
    info = os.lstat(path)
    parent = os.lstat(path.parent)
    ctx.check("attach path is a Unix socket", stat.S_ISSOCK(info.st_mode), info)
    ctx.check("attach socket mode is 0600", stat.S_IMODE(info.st_mode) == 0o600, oct(info.st_mode))
    ctx.check("attach socket owner is current uid", info.st_uid == os.getuid(), info.st_uid)
    ctx.check("attach directory is a real directory", stat.S_ISDIR(parent.st_mode), parent)
    ctx.check("attach directory mode is 0700", stat.S_IMODE(parent.st_mode) == 0o700, oct(parent.st_mode))
    ctx.check("attach directory owner is current uid", parent.st_uid == os.getuid(), parent.st_uid)


def validate_tool_schema(ctx: GroupContext, tools: list[dict[str, Any]], fixture_path: Path) -> None:
    fixture = json.loads(fixture_path.read_text(encoding="utf-8"))
    upstream_tools = fixture["toolsList"]["tools"]
    expected_by_name = {tool["name"]: tool for tool in upstream_tools}
    actual_by_name = {tool.get("name"): tool for tool in tools}
    ctx.check(
        len(tools) == 13 and set(actual_by_name) == EXPECTED_TOOLS,
        "tools/list exposes exactly the upstream 13 tools",
        sorted(actual_by_name),
    )
    ctx.check(set(expected_by_name) == EXPECTED_TOOLS, "upstream fixture has expected tools", sorted(expected_by_name))
    mismatches = []
    for name in sorted(EXPECTED_TOOLS):
        actual = actual_by_name[name]
        expected = expected_by_name[name]
        for key in ("inputSchema", "annotations"):
            if actual.get(key) != expected.get(key):
                mismatches.append(f"{name}.{key}")
    ctx.check(not mismatches, "all input schemas and annotations match upstream v0.2.1", mismatches)


def wait_read_contains(
    client: StdioClient,
    session_id: int,
    needle: str,
    timeout: float,
) -> str:
    def check() -> str | None:
        response = client.call_tool("terminal_read", {"sessionId": session_id, "rows": 40})
        text, _ = require_tool_ok(response, "poll session output")
        return text if needle in text else None

    return wait_until(check, timeout, f"screen containing {needle!r}", 0.15)


def wait_session_size(client: StdioClient, session_id: int, expected: str, timeout: float) -> str:
    def check() -> str | None:
        response = client.call_tool("terminal_read", {"sessionId": session_id, "rows": 2})
        text, _ = require_tool_ok(response, "poll session size")
        return text if expected in text else None

    return wait_until(check, timeout, f"session size {expected}", 0.15)


def run_cli_and_skills(config: RunConfig, result: GroupResult) -> None:
    ctx = GroupContext(result)
    unrelated = config.work / "unrelated cwd"
    unrelated.mkdir(parents=True, exist_ok=True)

    version = subprocess.run(
        [str(config.copied_binary), "--version"],
        cwd=str(unrelated),
        capture_output=True,
        timeout=5,
        check=False,
    )
    ctx.check(version.returncode == 0, "--version exits 0", version.stderr)
    ctx.check(bool(version.stdout.strip()), "--version prints a version", version.stdout)

    skills = subprocess.run(
        [str(config.copied_binary), "skills-dir"],
        cwd=str(unrelated),
        capture_output=True,
        timeout=5,
        check=False,
    )
    expected_skills = config.copied_binary.parent / "skills"
    ctx.check(skills.returncode == 0, "skills-dir exits 0 from another cwd", skills.stderr)
    ctx.check(
        Path(decode_output(skills.stdout).strip()) == expected_skills,
        "skills-dir resolves next to copied executable despite spaces/apostrophe",
        decode_output(skills.stdout),
    )
    skill_file = Path(decode_output(skills.stdout).strip()) / "terminal-use" / "SKILL.md"
    ctx.check(
        skill_file.is_file() and "terminal_batch" in skill_file.read_text(encoding="utf-8"),
        "bundled SKILL.md exists and describes MCP tools",
    )

    hidden = skill_file.with_suffix(".md.hidden")
    skill_file.rename(hidden)
    try:
        missing = subprocess.run(
            [str(config.copied_binary), "skills-dir"],
            cwd=str(unrelated),
            capture_output=True,
            timeout=5,
            check=False,
        )
    finally:
        hidden.rename(skill_file)
    ctx.check(
        missing.returncode != 0 and not missing.stdout,
        "skills-dir fails without bundled SKILL.md and keeps stdout empty",
        (missing.returncode, missing.stdout, missing.stderr),
    )


def run_shell_selection(config: RunConfig, result: GroupResult) -> None:
    ctx = GroupContext(result)
    cwd = config.work / "shell-selection cwd"
    cwd.mkdir(parents=True, exist_ok=True)

    env = base_env(config)
    env["SHELL"] = config.sh_shell
    client = StdioClient(config.copied_binary, [], cwd, env)
    try:
        client.initialize("shell-selection-explicit")
        created_msg = client.call_tool("terminal_create", {"label": "from-shell-env"})
        created, _ = require_tool_ok(created_msg, f"create with SHELL={config.sh_shell}")
        ctx.check(
            f"shell={config.sh_shell}" in created,
            "Linux shell defaults from $SHELL",
            created,
        )
        sid = parse_session_id(created)
        typed, _ = require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": "printf 'SHELL_SELECT=ok\\n'\n"}),
            "type in $SHELL session",
        )
        ctx.check("SHELL_SELECT=ok" in typed, "POSIX command runs in selected shell", typed)
        destroyed, _ = require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": sid}), "destroy")
        ctx.check(bool(destroyed), "destroy shell selection session")
        client.close()
    except Exception:
        client.abort()
        raise

    env = base_env(config)
    env.pop("SHELL", None)
    client = StdioClient(config.copied_binary, [], cwd, env)
    try:
        client.initialize("shell-selection-fallback")
        created_msg = client.call_tool("terminal_create", {"label": "fallback"})
        created, _ = require_tool_ok(created_msg, "create without SHELL")
        match = re.search(r"shell=(\S+)", created)
        ctx.check(match is not None, "fallback shell appears in create result", created)
        assert match is not None
        shell_path = match.group(1).rstrip(".")
        allowed_fallbacks = {"/bin/bash", "/bin/sh", config.bash_shell, config.sh_shell}
        fallback_ok = shell_path in allowed_fallbacks
        if not fallback_ok and os.path.exists(shell_path):
            fallback_ok = any(
                candidate and os.path.exists(candidate) and os.path.samefile(shell_path, candidate)
                for candidate in (config.bash_shell, config.sh_shell)
            )
        ctx.check(
            fallback_ok,
            "missing $SHELL falls back to /bin/bash or /bin/sh",
            shell_path,
        )
        sid = parse_session_id(created)
        require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": sid}), "destroy fallback")
        client.close()
    except Exception:
        client.abort()
        raise


def run_stdio_core(config: RunConfig, result: GroupResult) -> None:
    ctx = GroupContext(result)
    cwd = config.work / "working dir"
    cwd.mkdir(parents=True, exist_ok=True)
    home = config.work / "login-home"
    home.mkdir(parents=True, exist_ok=True)
    shell = config.bash_shell or config.sh_shell
    profile = home / (".bash_profile" if config.bash_shell else ".profile")
    profile.write_text("export E2E_LOGIN_LOADED=yes-login\n", encoding="utf-8")
    token = "stdio-secret-" + secrets.token_hex(16)
    nonce = secrets.token_hex(4)
    env = base_env(config)
    env[TOKEN_ENV] = token
    env["HOME"] = str(home)
    env["SHELL"] = config.sh_shell
    client = StdioClient(
        config.copied_binary,
        ["--shell", shell, "--cwd", str(cwd), "--cols", "101", "--rows", "19", "--login"],
        cwd,
        env,
    )
    try:
        init = client.initialize("linux-e2e-stdio")
        ctx.check("result" in init, "stdio initialize succeeds")
        tools_response = client.request("tools/list", {}, 20)
        require("error" not in tools_response, "tools/list failed", tools_response)
        tools = tools_response["result"]["tools"]
        validate_tool_schema(
            ctx,
            tools,
            config.repo / "tests/testdata/upstream/v0.2.1/tools-list.json",
        )

        listed, _ = require_tool_ok(client.call_tool("terminal_list", {}), "initial list")
        ctx.check("No sessions" in listed, "initial session list is empty", listed)
        bad = client.call_tool("terminal_create", {"cols": 0})
        require_tool_error(bad, "invalid cols")
        ctx.result.steps.append(CheckStep("invalid create arguments rejected", True))
        print("  [PASS] invalid create arguments rejected", flush=True)

        created, _ = require_tool_ok(
            client.call_tool("terminal_create", {"label": f"core-{nonce}"}),
            "create inherited Linux session",
        )
        sid = parse_session_id(created)
        pid = parse_pid(created)
        ctx.check("101x19" in created and str(cwd) in created, "CLI dimensions and cwd inherit into session", created)
        ctx.check(f"shell={shell}" in created, "explicit --shell is retained in session", created)
        environ_lines = proc_environ(pid)
        ctx.check(
            not any(line.startswith(TOKEN_ENV + "=") for line in environ_lines),
            "stdio child environ omits TERMINAL_USE_HTTP_TOKEN",
            [f"{x.split('=', 1)[0]}=<redacted>" for x in environ_lines if TOKEN_ENV in x],
        )
        ctx.check(token not in "\n".join(environ_lines), "stdio child environ omits token bytes")

        login_msg = client.call_tool(
            "terminal_type",
            {
                "sessionId": sid,
                "text": "printf 'LOGIN=<%s> CWD=%s\\n' \"${E2E_LOGIN_LOADED:-unset}\" \"$PWD\"\n",
            },
        )
        require_tool_ok(login_msg, "login/cwd command")
        wait_msg = client.call_tool(
            "terminal_wait",
            {"sessionId": sid, "pattern": r"LOGIN=<yes-login> CWD=", "timeoutMs": 10000},
        )
        wait_text, _ = require_tool_ok(wait_msg, "wait login output")
        ctx.check("matched" in wait_text, "--login loads login profile", wait_text)
        read_text, _ = require_tool_ok(
            client.call_tool("terminal_read", {"sessionId": sid, "rows": 40, "cursor": False}),
            "read login/cwd",
        )
        ctx.check(str(cwd) in read_text, "shell starts in CLI --cwd", read_text)

        state_value = f"kept-{nonce}"
        require_tool_ok(
            client.call_tool(
                "terminal_type",
                {"sessionId": sid, "text": f"E2E_STATE={state_value}\nprintf 'STATE=%s\\n' \"$E2E_STATE\"\n"},
            ),
            "set shell state",
        )
        state_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": f"STATE={state_value}", "timeoutMs": 5000}),
            "wait state output",
        )
        ctx.check("matched" in state_wait, "interactive shell preserves state across calls", state_wait)

        cjk = f"CJK=中文✓-{nonce}"
        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": f"printf '{cjk}\\n'\n"}),
            "type CJK output",
        )
        cjk_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": re.escape(cjk), "timeoutMs": 5000}),
            "wait CJK output",
        )
        ctx.check("matched" in cjk_wait, "UTF-8/CJK screen matching works", cjk_wait)

        press_marker = f"PRESS_{nonce}"
        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": f"printf '{press_marker}\\n'"}),
            "type command without Enter",
        )
        press_result, _ = require_tool_ok(
            client.call_tool("terminal_press", {"sessionId": sid, "key": "Enter"}),
            "press Enter",
        )
        ctx.check("Pressed Enter" in press_result, "terminal_press reports key", press_result)
        press_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": press_marker, "timeoutMs": 5000}),
            "wait press marker",
        )
        ctx.check("matched" in press_wait, "terminal_press submits typed command", press_wait)

        timed_out, _ = require_tool_ok(
            client.call_tool(
                "terminal_wait",
                {"sessionId": sid, "pattern": f"NEVER_{nonce}", "timeoutMs": 250},
            ),
            "wait timeout",
        )
        ctx.check("Timed out" in timed_out, "terminal_wait reports timeout", timed_out)
        quiet, _ = require_tool_ok(
            client.call_tool(
                "terminal_wait",
                {"sessionId": sid, "until": "quiet", "quietMs": 100, "timeoutMs": 3000},
            ),
            "wait quiet",
        )
        ctx.check("quiet" in quiet.lower(), "terminal_wait supports quiet", quiet)

        resize_result, _ = require_tool_ok(
            client.call_tool("terminal_resize", {"sessionId": sid, "cols": 109, "rows": 27}),
            "resize session",
        )
        ctx.check("109x27" in resize_result, "terminal_resize updates VT dimensions", resize_result)
        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": "stty size\n"}),
            "query stty size",
        )
        stty_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": r"^27 109$", "timeoutMs": 5000}),
            "wait stty size",
        )
        ctx.check("matched" in stty_wait, "kernel PTY size follows terminal_resize", stty_wait)

        batch_marker_one = f"BATCH_ONE_{nonce}"
        batch_marker_two = f"BATCH_TWO_{nonce}"
        batch_msg = client.call_tool(
            "terminal_batch",
            {
                "sessionId": sid,
                "actions": [
                    {"type": "type", "text": f"printf '{batch_marker_one}\\n'\n"},
                    {"type": "wait", "pattern": batch_marker_one, "timeoutMs": 5000},
                    {"type": "type", "text": f"printf '{batch_marker_two}\\n'\n"},
                    {"type": "wait", "pattern": batch_marker_two, "timeoutMs": 5000},
                ],
            },
            30,
        )
        batch_text, _ = require_tool_ok(batch_msg, "terminal_batch")
        ctx.check("Ran all 4 actions" in batch_text, "terminal_batch runs ordered actions", batch_text)

        screenshot_msg = client.call_tool("terminal_screenshot", {"sessionId": sid})
        shot_text, shot_images = require_tool_ok(screenshot_msg, "inline screenshot")
        ctx.check("109x27" in shot_text, "screenshot reports current terminal state", shot_text)
        ctx.check(len(shot_images) == 1, "inline screenshot returns one image", len(shot_images))
        mime, png = shot_images[0]
        width, height = png_dimensions(png)
        ctx.check(
            mime == "image/png" and width > 0 and height > 0,
            "inline screenshot is a valid non-empty PNG",
            (mime, width, height, len(png)),
        )

        png_file = config.work / "shot with quote ' x.png"
        file_shot_text, file_shot_images = require_tool_ok(
            client.call_tool("terminal_screenshot", {"sessionId": sid, "filePath": str(png_file)}),
            "screenshot to filePath",
        )
        ctx.check(png_file.is_file(), "screenshot honors filePath containing spaces/apostrophe", file_shot_text)
        png_dimensions(png_file.read_bytes())
        ctx.check(not file_shot_images, "filePath screenshot returns path text instead of inline image")

        preview_text, preview_images = require_tool_ok(
            client.call_tool("terminal_click", {"sessionId": sid, "col": 5, "row": 3, "preview": True}),
            "click preview",
        )
        ctx.check("PREVIEW" in preview_text and len(preview_images) == 1, "click preview returns PNG without clicking")
        ctx.check(png_dimensions(preview_images[0][1])[0] > 0, "click preview PNG is decodable")

        scroll_error = client.call_tool("terminal_scroll", {"sessionId": sid, "direction": "up", "amount": 1})
        scroll_text = require_tool_error(scroll_error, "scroll plain shell")
        ctx.check("scroll" in scroll_text.lower() or "Nothing" in scroll_text, "plain-shell scroll error is explanatory", scroll_text)

        soft_marker = f"SOFT_{nonce}"
        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": f"printf '{soft_marker}\\n'\n"}),
            "print soft reset marker",
        )
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": soft_marker, "timeoutMs": 5000}),
            "wait soft reset marker",
        )
        soft, _ = require_tool_ok(client.call_tool("terminal_reset", {"sessionId": sid}), "soft reset")
        ctx.check("Soft reset" in soft, "soft reset reports success", soft)
        after_soft, _ = require_tool_ok(client.call_tool("terminal_read", {"sessionId": sid, "rows": 40}), "read after soft reset")
        ctx.check(soft_marker not in after_soft, "soft reset clears screen/history", after_soft)
        require_tool_ok(
            client.call_tool(
                "terminal_type",
                {"sessionId": sid, "text": "printf 'STATE_AFTER=%s\\n' \"$E2E_STATE\"\n"},
            ),
            "type after soft reset",
        )
        soft_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": f"STATE_AFTER={state_value}", "timeoutMs": 5000}),
            "wait state after soft reset",
        )
        ctx.check("matched" in soft_wait, "soft reset preserves shell process and variables", soft_wait)

        command = (
            f"printf 'CMD_OUT_{nonce}\\n'; "
            f"printf 'CMD_ERR_{nonce}\\n' >&2; "
            "exit 7"
        )
        cmd_created, _ = require_tool_ok(
            client.call_tool(
                "terminal_create",
                {"label": "cmd-exit", "shell": shell, "command": command, "cols": 70, "rows": 15},
            ),
            "create command session",
        )
        cmd_id = parse_session_id(cmd_created)
        cmd_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": cmd_id, "timeoutMs": 10000}),
            "wait command exit",
        )
        ctx.check("exit code 7" in cmd_wait, "command session reports real exit code", cmd_wait)
        cmd_read, _ = require_tool_ok(
            client.call_tool("terminal_read", {"sessionId": cmd_id, "rows": 40}),
            "read exited command",
        )
        ctx.check(
            f"CMD_OUT_{nonce}" in cmd_read and f"CMD_ERR_{nonce}" in cmd_read and "exit code 7" in cmd_read,
            "exited command keeps final screen and exit status",
            cmd_read,
        )
        cmd_type_error = require_tool_error(
            client.call_tool("terminal_type", {"sessionId": cmd_id, "text": "printf 'should-not-run'\n"}),
            "type into exited command",
        )
        ctx.check(
            "exited" in cmd_type_error.lower() or "no process" in cmd_type_error.lower(),
            "input into exited command is rejected clearly",
            cmd_type_error,
        )
        rerun, _ = require_tool_ok(
            client.call_tool("terminal_reset", {"sessionId": cmd_id, "hardReset": True}),
            "hard reset command",
        )
        ctx.check("Hard reset" in rerun, "hard reset reports command rerun", rerun)
        cmd_wait_two, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": cmd_id, "timeoutMs": 10000}),
            "wait command rerun exit",
        )
        ctx.check("exit code 7" in cmd_wait_two, "hard reset reruns command and preserves exit status", cmd_wait_two)
        require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": cmd_id}), "destroy command")

        unknown = require_tool_error(
            client.call_tool("terminal_read", {"sessionId": 999999}),
            "unknown session",
        )
        ctx.check("Unknown sessionId" in unknown, "unknown session returns explanatory error", unknown)

        listed_before_destroy, _ = require_tool_ok(client.call_tool("terminal_list", {}), "list before destroy")
        ctx.check(f"[{sid}" in listed_before_destroy, "terminal_list includes live session", listed_before_destroy)
        destroyed, _ = require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": sid}), "destroy main session")
        ctx.check("Destroyed session" in destroyed, "terminal_destroy confirms removal", destroyed)
        listed_after_destroy, _ = require_tool_ok(client.call_tool("terminal_list", {}), "list after destroy")
        ctx.check(f"[{sid}" not in listed_after_destroy, "destroyed session no longer listed", listed_after_destroy)

        client.close()
        ctx.check(token not in client.stderr.text, "stdio stderr does not contain token")
    except Exception:
        client.abort()
        raise


TUI_SOURCE = r'''#!/usr/bin/env python3
import os
import select
import sys
import termios
import tty

fd = 0
original = termios.tcgetattr(fd)
tty.setraw(fd)
state = {"count": 0, "up": 0, "click": 0, "scroll": 0}
enter = b"\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h"
leave = b"\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l"

def render():
    text = (
        "TUI READY\n"
        f"TUI COUNT={state['count']} UP={state['up']} CLICK={state['click']} SCROLL={state['scroll']}\n"
        "Press a, ArrowUp, click/scroll, or q to quit\n"
    ).encode()
    os.write(1, b"\x1b[2J\x1b[H" + text)

os.write(1, enter)
render()
buf = b""
try:
    while True:
        ready, _, _ = select.select([fd], [], [], 0.2)
        if not ready:
            continue
        chunk = os.read(fd, 4096)
        if not chunk:
            break
        buf += chunk
        changed = False
        while buf:
            if buf.startswith(b"\x1b[<"):
                end = -1
                for marker in (b"M", b"m"):
                    pos = buf.find(marker, 3)
                    if pos >= 0 and (end < 0 or pos < end):
                        end = pos
                if end < 0:
                    break
                seq = buf[: end + 1]
                buf = buf[end + 1 :]
                parts = seq[3:-1].split(b";")
                if len(parts) == 3 and seq.endswith(b"M"):
                    try:
                        button = int(parts[0])
                        if button == 0:
                            state["click"] += 1
                            changed = True
                        elif button in (64, 65):
                            state["scroll"] += 1
                            changed = True
                    except ValueError:
                        pass
                continue
            if buf.startswith(b"\x1b["):
                if len(buf) < 3:
                    break
                if buf[2:3] == b"A" and buf[:3] == b"\x1b[A":
                    state["up"] += 1
                    changed = True
                    buf = buf[3:]
                    continue
                if buf[2:3] in b"ABCD":
                    buf = buf[3:]
                    continue
                if 0x40 <= buf[2] <= 0x7e:
                    buf = buf[3:]
                    continue
                buf = buf[1:]
                continue
            if buf.startswith(b"\x1bO"):
                if len(buf) < 3:
                    break
                if buf[2:3] == b"A":
                    state["up"] += 1
                    changed = True
                buf = buf[3:]
                continue
            byte = buf[:1]
            buf = buf[1:]
            if byte == b"q":
                raise SystemExit(0)
            if byte == b"a":
                state["count"] += 1
                changed = True
        if changed:
            render()
finally:
    os.write(1, leave)
    termios.tcsetattr(fd, termios.TCSADRAIN, original)
'''


def run_attach_and_tui(config: RunConfig, result: GroupResult) -> None:
    ctx = GroupContext(result)
    cwd = config.work / "attach cwd"
    cwd.mkdir(parents=True, exist_ok=True)
    nonce = secrets.token_hex(4)
    shell = config.bash_shell or config.sh_shell
    env = base_env(config)
    client = StdioClient(
        config.copied_binary,
        ["--shell", shell, "--cwd", str(cwd), "--cols", "80", "--rows", "24"],
        cwd,
        env,
    )
    try:
        client.initialize("linux-e2e-attach-tui")
        created, _ = require_tool_ok(
            client.call_tool("terminal_create", {"label": f"attach-{nonce}", "cols": 80, "rows": 24}),
            "create attach session",
        )
        sid = parse_session_id(created)
        replay_marker = f"ATTACH_REPLAY_{nonce}"
        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": sid, "text": f"printf '{replay_marker}\\n'\n"}),
            "print attach replay marker",
        )
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": sid, "pattern": replay_marker, "timeoutMs": 5000}),
            "wait attach replay marker",
        )

        tokens = extract_attach_command(created, sid)
        ctx.check(
            Path(tokens[0]).resolve() == config.copied_binary.resolve(),
            "POSIX attach prompt preserves executable path with spaces/apostrophe",
            tokens,
        )
        ctx.check(
            not any(token in ("&", "powershell.exe", "cmd.exe") for token in tokens)
            and "\\\\.\\pipe\\" not in " ".join(tokens),
            "attach prompt contains no PowerShell/CMD or pipe syntax",
            tokens,
        )
        socket_path = find_socket_token(tokens)
        assert_private_socket(ctx, socket_path)

        attach_cwd = config.work / "attach client cwd"
        attach_cwd.mkdir(exist_ok=True)
        with PtyProcess(tokens + ["--resize"], 91, 27, attach_cwd, env=env) as attach:
            attach.wait_for(
                lambda data: b"attached to session" in data and replay_marker.encode() in data,
                15,
                "attach banner and replay",
            )
            ctx.result.steps.append(CheckStep("attach replays current screen", True))
            print("  [PASS] attach replays current screen", flush=True)
            during_flags = attach.lflags()
            ctx.check(
                (during_flags & termios.ICANON) == 0 or (during_flags & termios.ECHO) == 0,
                "attach client puts its real TTY into raw mode",
                (attach.baseline_lflags, during_flags),
            )
            wait_session_size(client, sid, "91x27", 8)
            ctx.result.steps.append(CheckStep("attach --resize applies initial size", True))
            print("  [PASS] attach --resize applies initial size", flush=True)

            attach.resize(97, 29)
            try:
                wait_session_size(client, sid, "97x29", 8)
                sigwinch_ok = True
                sigwinch_detail = None
            except Exception as exc:
                sigwinch_ok = False
                sigwinch_detail = str(exc)
            ctx.soft_check("attach propagates SIGWINCH resize", sigwinch_ok, sigwinch_detail)
            current_size = "97x29" if sigwinch_ok else "91x27"

            attach_marker = f"ATTACH_INPUT_{nonce}"
            attach.write(f"printf '{attach_marker}\\n'\r".encode())
            attach.wait_for(lambda data: attach_marker.encode() in data, 8, "attach input echo")
            wait_read_contains(client, sid, attach_marker, 8)
            ctx.result.steps.append(CheckStep("attach input reaches live PTY and MCP", True))
            print("  [PASS] attach input reaches live PTY and MCP", flush=True)

            attach.write(b"\x1d")
            code = attach.wait_exit(8)
            ctx.check(code == 0, "Ctrl+] detaches attach client cleanly", code)
            restored = attach.lflags()
            mask = termios.ICANON | termios.ECHO | termios.ISIG | termios.IEXTEN
            ctx.check(
                (attach.baseline_lflags & mask) == (restored & mask),
                "attach restores raw-mode termios flags after Ctrl+]",
                (attach.baseline_lflags, restored),
            )
            ctx.check(Path(socket_path).exists(), "socket remains after detach for reconnection")

        with PtyProcess(tokens, 60, 20, attach_cwd, env=env) as reconnect:
            reconnect.wait_for(
                lambda data: b"attached to session" in data and attach_marker.encode() in data,
                15,
                "reconnect replay",
            )
            ctx.result.steps.append(CheckStep("attach reconnects and replays updated screen", True))
            print("  [PASS] attach reconnects and replays updated screen", flush=True)
            wait_session_size(client, sid, current_size, 5)
            ctx.result.steps.append(CheckStep("reconnect without --resize preserves session size", True))
            print("  [PASS] reconnect without --resize preserves session size", flush=True)
            second_marker = f"ATTACH_RECONNECT_{nonce}"
            reconnect.write(f"printf '{second_marker}\\n'\r".encode())
            reconnect.wait_for(lambda data: second_marker.encode() in data, 8, "reconnect input echo")
            wait_read_contains(client, sid, second_marker, 8)
            reconnect.write(b"\x1d")
            ctx.check(reconnect.wait_exit(8) == 0, "second Ctrl+] detach exits 0")

        require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": sid}), "destroy attach session")
        wait_until(lambda: not os.path.lexists(socket_path), 8, "socket cleanup after destroy")
        ctx.result.steps.append(CheckStep("destroy removes Unix socket", True))
        print("  [PASS] destroy removes Unix socket", flush=True)

        tui_path = config.work / "mini fullscreen tui.py"
        tui_path.write_text(TUI_SOURCE, encoding="utf-8")
        command = f"exec {shlex.quote(sys.executable)} {shlex.quote(str(tui_path))}"
        tui_created, _ = require_tool_ok(
            client.call_tool(
                "terminal_create",
                {
                    "label": "real-tui",
                    "shell": shell,
                    "command": command,
                    "cols": 80,
                    "rows": 24,
                },
            ),
            "create real TUI command session",
        )
        tui_id = parse_session_id(tui_created)
        tui_wait, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "TUI READY", "timeoutMs": 10000}),
            "wait TUI ready",
        )
        ctx.check("matched" in tui_wait, "full-screen TUI starts on a real PTY", tui_wait)
        tui_read, _ = require_tool_ok(
            client.call_tool("terminal_read", {"sessionId": tui_id, "rows": 30}),
            "read TUI",
        )
        ctx.check(
            "(alt buffer active)" in tui_read and "TUI COUNT=0" in tui_read,
            "TUI uses alternate screen and renders initial state",
            tui_read,
        )

        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": tui_id, "text": "a"}),
            "type a into TUI",
        )
        tui_wait_count, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "TUI COUNT=1", "timeoutMs": 5000}),
            "wait TUI count",
        )
        ctx.check("matched" in tui_wait_count, "TUI redraws after terminal_type", tui_wait_count)
        require_tool_ok(
            client.call_tool("terminal_press", {"sessionId": tui_id, "key": "ArrowUp"}),
            "press ArrowUp in TUI",
        )
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "UP=1", "timeoutMs": 5000}),
            "wait TUI arrow",
        )
        click_result, _ = require_tool_ok(
            client.call_tool(
                "terminal_click",
                {"sessionId": tui_id, "col": 8, "row": 5, "preview": False},
            ),
            "real click in TUI",
        )
        ctx.check("Clicked" in click_result, "terminal_click sends mouse event", click_result)
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "CLICK=1", "timeoutMs": 5000}),
            "wait TUI click",
        )
        scroll_result, _ = require_tool_ok(
            client.call_tool(
                "terminal_scroll",
                {"sessionId": tui_id, "direction": "up", "amount": 2},
            ),
            "real scroll in TUI",
        )
        ctx.check("Scrolled up 2 notches" in scroll_result, "terminal_scroll uses mouse wheel in TUI", scroll_result)
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "SCROLL=2", "timeoutMs": 5000}),
            "wait TUI scroll",
        )
        batch_text, _ = require_tool_ok(
            client.call_tool(
                "terminal_batch",
                {
                    "sessionId": tui_id,
                    "actions": [
                        {"type": "type", "text": "a"},
                        {"type": "wait", "pattern": "TUI COUNT=2", "timeoutMs": 5000},
                    ],
                },
            ),
            "batch against TUI",
        )
        ctx.check("Ran all 2 actions" in batch_text, "terminal_batch drives full-screen TUI", batch_text)

        tui_shot_text, tui_shot_images = require_tool_ok(
            client.call_tool("terminal_screenshot", {"sessionId": tui_id}),
            "TUI screenshot",
        )
        ctx.check(
            "(alt buffer active)" in tui_shot_text
            and len(tui_shot_images) == 1
            and png_dimensions(tui_shot_images[0][1])[0] > 0,
            "TUI screenshot renders alternate-screen content",
            tui_shot_text,
        )

        require_tool_ok(
            client.call_tool("terminal_type", {"sessionId": tui_id, "text": "q"}),
            "quit TUI",
        )
        tui_exit, _ = require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "timeoutMs": 8000}),
            "wait TUI exit",
        )
        ctx.check("exit code 0" in tui_exit, "TUI exits cleanly leaving command session readable", tui_exit)
        require_tool_ok(
            client.call_tool("terminal_reset", {"sessionId": tui_id, "hardReset": True}),
            "hard reset TUI command",
        )
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "pattern": "TUI READY", "timeoutMs": 10000}),
            "rerun TUI after hard reset",
        )
        require_tool_ok(client.call_tool("terminal_type", {"sessionId": tui_id, "text": "q"}), "quit rerun TUI")
        require_tool_ok(
            client.call_tool("terminal_wait", {"sessionId": tui_id, "timeoutMs": 8000}),
            "wait rerun TUI exit",
        )
        require_tool_ok(client.call_tool("terminal_destroy", {"sessionId": tui_id}), "destroy TUI")
        client.close()
    except Exception:
        client.abort()
        raise


def http_start_failure(config: RunConfig, env_value: str | None) -> subprocess.CompletedProcess[bytes]:
    env = base_env(config)
    if env_value is None:
        env.pop(TOKEN_ENV, None)
    else:
        env[TOKEN_ENV] = env_value
    return subprocess.run(
        [
            str(config.copied_binary),
            "--transport",
            "http",
            "--listen",
            "127.0.0.1:0",
        ],
        cwd=str(config.work),
        env=env,
        capture_output=True,
        timeout=8,
        check=False,
    )


def run_http_security(config: RunConfig, result: GroupResult) -> None:
    ctx = GroupContext(result)
    missing = http_start_failure(config, None)
    ctx.check(missing.returncode != 0, "HTTP mode refuses missing token", missing.stderr)
    ctx.check(TOKEN_ENV.encode() in missing.stderr, "missing-token error names environment variable", missing.stderr)
    blank = http_start_failure(config, "   ")
    ctx.check(blank.returncode != 0, "HTTP mode refuses blank token", blank.stderr)

    token = "local-" + secrets.token_hex(20)
    nonce = secrets.token_hex(4)
    env = base_env(config)
    env[TOKEN_ENV] = token
    env["SHELL"] = config.bash_shell or config.sh_shell
    proc = subprocess.Popen(
        [
            str(config.copied_binary),
            "--transport",
            "http",
            "--listen",
            "127.0.0.1:0",
            "--http-trusted-host",
            "trusted.e2e",
            "--http-trusted-origin",
            "https://trusted.e2e",
        ],
        cwd=str(config.work),
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        start_new_session=True,
    )
    assert proc.stdout and proc.stderr
    stderr = LogCollector(proc.stderr)
    try:
        match = stderr.wait_regex(r'\baddr=("?)([^\s"]+)\1', 12)
        addr = match.group(2)
        _, port_text = addr.rsplit(":", 1)
        port = int(port_text)
        ctx.check(port > 0, "HTTP server reports its ephemeral listen address", addr)

        status, _, _ = raw_http(
            port,
            "POST",
            {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"},
            b"{}",
        )
        ctx.check(status == 401, "HTTP rejects missing bearer token with 401", status)
        status, _, _ = raw_http(
            port,
            "POST",
            {
                "Authorization": "Bearer wrong-token",
                "Content-Type": "application/json",
                "Accept": "application/json, text/event-stream",
            },
            b"{}",
        )
        ctx.check(status == 401, "HTTP rejects wrong bearer token with 401", status)
        status, _, _ = raw_http(
            port,
            "POST",
            {
                "Authorization": f"Bearer {token}",
                "Host": "evil.invalid",
                "Content-Type": "application/json",
                "Accept": "application/json, text/event-stream",
            },
            b"{}",
        )
        ctx.check(status == 403, "HTTP rejects untrusted Host with 403", status)
        status, _, _ = raw_http(
            port,
            "POST",
            {
                "Authorization": f"Bearer {token}",
                "Origin": "https://evil.invalid",
                "Content-Type": "application/json",
                "Accept": "application/json, text/event-stream",
            },
            b"{}",
        )
        ctx.check(status == 403, "HTTP rejects untrusted Origin with 403", status)

        client_a = HttpClient(port, token, "http-e2e-a")
        response = client_a.initialize()
        ctx.check(response.get("result", {}).get("protocolVersion") == DEFAULT_PROTOCOL, "HTTP initialize succeeds")
        ctx.check(bool(client_a.session_id), "HTTP initialize returns Mcp-Session-Id")
        tools_response = client_a.request("tools/list", {})
        assert tools_response is not None
        names = {tool.get("name") for tool in tools_response.get("result", {}).get("tools", [])}
        ctx.check(names == EXPECTED_TOOLS, "HTTP tools/list exposes the same 13-tool contract", sorted(names))

        shell_created, _ = require_tool_ok(
            client_a.call_tool(
                "terminal_create",
                {"label": f"http-{nonce}", "cwd": str(config.work), "cols": 88, "rows": 26},
            ),
            "create HTTP session",
        )
        sid = parse_session_id(shell_created)
        shell_pid = parse_pid(shell_created)
        attach_tokens = extract_attach_command(shell_created, sid)
        http_socket = find_socket_token(attach_tokens)

        environ_lines = proc_environ(shell_pid)
        ctx.check(
            not any(line.startswith(TOKEN_ENV + "=") for line in environ_lines),
            "HTTP-spawned shell environ omits TERMINAL_USE_HTTP_TOKEN",
            [f"{x.split('=', 1)[0]}=<redacted>" for x in environ_lines if TOKEN_ENV in x],
        )
        ctx.check(token not in "\n".join(environ_lines), "HTTP token does not appear in /proc/<pid>/environ")

        client_b = HttpClient(port, token, "http-e2e-b")
        client_b.initialize()
        listed, _ = require_tool_ok(client_b.call_tool("terminal_list", {}), "list from fresh HTTP MCP session")
        ctx.check(f"[{sid}" in listed, "terminal sessions survive MCP HTTP reconnect/new session", listed)
        use_headers = {
            "Host": "trusted.e2e",
            "Origin": "https://trusted.e2e",
        }
        trusted_read, _ = require_tool_ok(
            client_b.call_tool(
                "terminal_type",
                {
                    "sessionId": sid,
                    "text": "printf 'HTTP_TOKEN=<%s>\\n' \"${TERMINAL_USE_HTTP_TOKEN-unset}\"\n",
                },
                extra_headers=use_headers,
            ),
            "trusted Host/Origin tool call",
        )
        ctx.check("HTTP_TOKEN=<unset>" in trusted_read, "HTTP token is absent from shell environment", trusted_read)
        trusted_read2, _ = require_tool_ok(
            client_b.call_tool(
                "terminal_wait",
                {"sessionId": sid, "pattern": "HTTP_TOKEN=<unset>", "timeoutMs": 5000},
                extra_headers=use_headers,
            ),
            "trusted wait",
        )
        ctx.check("matched" in trusted_read2, "trusted Host and Origin are accepted", trusted_read2)

        sleep_created, _ = require_tool_ok(
            client_b.call_tool(
                "terminal_create",
                {
                    "label": "http-sleep",
                    "shell": config.bash_shell or config.sh_shell,
                    "command": "sleep 300",
                    "cwd": str(config.work),
                },
            ),
            "create shutdown sentinel command",
        )
        sleep_id = parse_session_id(sleep_created)
        sleep_pid = parse_pid(sleep_created)
        sleep_tokens = extract_attach_command(sleep_created, sleep_id)
        sleep_socket = find_socket_token(sleep_tokens)
        ctx.check(proc_alive(sleep_pid), "HTTP shutdown sentinel process is alive before SIGTERM")

        proc.send_signal(signal.SIGTERM)
        try:
            code = proc.wait(timeout=12)
        except subprocess.TimeoutExpired:
            raise SmokeFailure("HTTP server did not exit within 12s after SIGTERM")
        ctx.check(code == 0, "HTTP server handles SIGTERM and exits 0", code)
        wait_until(lambda: not proc_alive(shell_pid), 8, "shell process cleanup")
        wait_until(lambda: not proc_alive(sleep_pid), 8, "sleep process cleanup")
        ctx.result.steps.append(CheckStep("SIGTERM reaps spawned session processes", True))
        print("  [PASS] SIGTERM reaps spawned session processes", flush=True)
        wait_until(lambda: not os.path.lexists(http_socket), 8, "HTTP shell socket cleanup")
        wait_until(lambda: not os.path.lexists(sleep_socket), 8, "HTTP sleep socket cleanup")
        ctx.result.steps.append(CheckStep("SIGTERM removes all Unix sockets", True))
        print("  [PASS] SIGTERM removes all Unix sockets", flush=True)

        logs = stderr.text
        ctx.check(token not in logs, "HTTP server stderr does not contain bearer token")
        ctx.check(token not in decode_output(proc.stdout.read()), "HTTP server stdout does not contain bearer token")
    except Exception:
        terminate_group(proc)
        raise
    finally:
        terminate_group(proc)


GROUPS: list[tuple[str, Callable[[RunConfig, GroupResult], None]]] = [
    ("cli-skills", run_cli_and_skills),
    ("shell-selection", run_shell_selection),
    ("stdio-core", run_stdio_core),
    ("attach-tui", run_attach_and_tui),
    ("http-security", run_http_security),
]


def prepare_workspace(args: argparse.Namespace) -> tuple[RunConfig, tempfile.TemporaryDirectory[str]]:
    binary = Path(args.binary).expanduser().resolve()
    repo = Path(args.repo).expanduser().resolve()
    require(binary.is_file(), f"binary not found: {binary}")
    require(os.access(binary, os.X_OK), f"binary is not executable: {binary}")
    require((repo / "skills/terminal-use/SKILL.md").is_file(), f"repo skills are missing under {repo}")
    require(
        (repo / "tests/testdata/upstream/v0.2.1/tools-list.json").is_file(),
        f"upstream schema fixture is missing under {repo}",
    )
    temporary = tempfile.TemporaryDirectory(prefix="terminal-use-linux-e2e-")
    work = Path(temporary.name)
    copied_dir = work / "bin dir with space and ' quote"
    copied_dir.mkdir(parents=True)
    copied = copied_dir / "terminal-use"
    shutil.copyfile(binary, copied)
    copied.chmod(0o755)
    shutil.copytree(repo / "skills", copied_dir / "skills")
    runtime_dir = work / "runtime"
    runtime_dir.mkdir(mode=0o700)
    runtime_dir.chmod(0o700)
    bash_shell = shutil.which("bash")
    sh_shell = shutil.which("sh")
    require(sh_shell is not None, "Linux test requires sh on PATH")
    config = RunConfig(
        binary=binary,
        repo=repo,
        work=work,
        copied_binary=copied,
        timeout=args.timeout,
        groups=set(args.groups.split(",")) if args.groups else {name for name, _ in GROUPS},
        bash_shell=bash_shell,
        sh_shell=sh_shell,
        runtime_dir=runtime_dir,
    )
    return config, temporary


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, help="Linux terminal-use executable")
    parser.add_argument("--repo", default=".", help="terminal-use-go repository root")
    parser.add_argument("--timeout", type=float, default=60.0, help="overall per-operation hint")
    parser.add_argument(
        "--groups",
        default="",
        help="comma-separated subset: cli-skills,shell-selection,stdio-core,attach-tui,http-security",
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
                if group.ok:
                    print(f"  [PASS] group {name} ({time.time() - began:.1f}s)", flush=True)
                else:
                    print(f"  [FAIL] group {name} ({time.time() - began:.1f}s)", flush=True)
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
        "copiedBinary": str(config.copied_binary),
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
                "steps": [
                    {"name": step.name, "ok": step.ok, "detail": step.detail}
                    for step in group.steps
                ],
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
        print(f"  {'PASS' if group.ok else 'FAIL'} {group.name}" + (f": {group.error}" if group.error else ""))
    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
