#!/usr/bin/env python3
"""Self contained Linux integration probe for managed SSH password auth.

The fixture is disposable: it creates a random password, an sshd host key,
known_hosts files, an SSH configuration, and a credentials JSON document under
one 0700 temporary directory. A tiny LD_PRELOAD library supplies only the
fixture user's shadow entry to sshd, so the probe never changes the machine's
password database and never asks the caller for a secret.
"""
from __future__ import annotations

import getpass
import json
import os
import selectors
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path
from typing import Any


ROOT = Path(__file__).resolve().parents[2]


def pids_below(root: int) -> set[int]:
    result = {root}
    changed = True
    while changed:
        changed = False
        for item in Path("/proc").iterdir():
            if not item.name.isdigit():
                continue
            try:
                status = (item / "status").read_text(errors="replace")
            except OSError:
                continue
            parent = next((line for line in status.splitlines() if line.startswith("PPid:")), "")
            if parent and int(parent.split()[1]) in result and int(item.name) not in result:
                result.add(int(item.name))
                changed = True
    return result


def secret_hits(secret: str, pids: set[int]) -> list[str]:
    hits: list[str] = []
    needle = secret.encode()
    for pid in sorted(pids):
        for name in ("cmdline", "environ"):
            try:
                if needle in (Path("/proc") / str(pid) / name).read_bytes():
                    hits.append(f"{pid}/{name}")
            except OSError:
                pass
    return hits


def redact(value: Any, secret: str) -> Any:
    if isinstance(value, str):
        return value.replace(secret, "<synthetic-password-redacted>")
    if isinstance(value, list):
        return [redact(item, secret) for item in value]
    if isinstance(value, dict):
        return {key: redact(item, secret) for key, item in value.items()}
    return value


class MCPStdio:
    def __init__(self, command: list[str], env: dict[str, str]) -> None:
        self.proc = subprocess.Popen(
            command, cwd=ROOT, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, text=True, bufsize=1, start_new_session=True,
        )
        self.next_id = 1

    def request(self, method: str, params: dict[str, Any] | None = None, timeout: float = 30) -> dict[str, Any]:
        if self.proc.stdin is None or self.proc.stdout is None:
            raise RuntimeError("MCP stdio pipes are unavailable")
        request_id = self.next_id
        self.next_id += 1
        message = {"jsonrpc": "2.0", "id": request_id, "method": method}
        if params is not None:
            message["params"] = params
        self.proc.stdin.write(json.dumps(message, separators=(",", ":")) + "\n")
        self.proc.stdin.flush()
        selector = selectors.DefaultSelector()
        selector.register(self.proc.stdout, selectors.EVENT_READ)
        deadline = time.monotonic() + timeout
        try:
            while time.monotonic() < deadline:
                if not selector.select(max(0.05, deadline - time.monotonic())):
                    continue
                line = self.proc.stdout.readline()
                if not line:
                    raise RuntimeError(f"MCP server exited with {self.proc.poll()}")
                response = json.loads(line)
                if response.get("id") == request_id:
                    return response
            raise TimeoutError(f"MCP request timed out: {method}")
        finally:
            selector.close()

    def notify(self, method: str, params: dict[str, Any] | None = None) -> None:
        if self.proc.stdin is None:
            raise RuntimeError("MCP stdin is unavailable")
        message = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            message["params"] = params
        self.proc.stdin.write(json.dumps(message, separators=(",", ":")) + "\n")
        self.proc.stdin.flush()

    def close(self) -> tuple[str, str, int | None]:
        if self.proc.stdin is not None and not self.proc.stdin.closed:
            self.proc.stdin.close()
        try:
            self.proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            os.killpg(self.proc.pid, signal.SIGTERM)
            try:
                self.proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                os.killpg(self.proc.pid, signal.SIGKILL)
                self.proc.wait()
        stderr = self.proc.stderr.read() if self.proc.stderr else ""
        return "", stderr, self.proc.returncode


def text_content(result: dict[str, Any]) -> str:
    return "\n".join(
        item.get("text", "") for item in result.get("result", {}).get("content", [])
        if item.get("type") == "text"
    )


def structured(result: dict[str, Any]) -> dict[str, Any]:
    value = result.get("result", {}).get("structuredContent", {})
    return value if isinstance(value, dict) else {}


def run(argv: list[str], *, env: dict[str, str] | None = None, timeout: float = 30) -> tuple[int, str, str]:
    proc = subprocess.run(argv, cwd=ROOT, env=env, text=True, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, timeout=timeout, check=False)
    return proc.returncode, proc.stdout, proc.stderr


def write_shadow_preload(path: Path, user: str, password_hash: str, lookup_log: Path) -> None:
    # The password itself is deliberately absent from this source. The hash is
    # enough for libc crypt(3) and is not useful as a password credential.
    source = f'''#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <shadow.h>
#include <string.h>
#include <unistd.h>

static const char target_user[] = {json.dumps(user)};
static const char target_hash[] = {json.dumps(password_hash)};
static const char lookup_path[] = {json.dumps(str(lookup_log))};
static struct spwd synthetic;

static void note_lookup(void) {{
    int fd = open(lookup_path, O_WRONLY | O_CREAT | O_APPEND, 0600);
    if (fd >= 0) {{ if (write(fd, "lookup\\n", 7) < 0) {{ }} (void)close(fd); }}
}}

struct spwd *getspnam(const char *name) {{
    if (!name || strcmp(name, target_user) != 0) return 0;
    synthetic.sp_namp = (char *)target_user;
    synthetic.sp_pwdp = (char *)target_hash;
    synthetic.sp_lstchg = -1; synthetic.sp_min = -1; synthetic.sp_max = -1;
    synthetic.sp_warn = -1; synthetic.sp_inact = -1; synthetic.sp_expire = -1;
    synthetic.sp_flag = 0; note_lookup(); return &synthetic;
}}

int getspnam_r(const char *name, struct spwd *result, char *buffer,
              size_t buflen, struct spwd **resultp) {{
    if (!name || strcmp(name, target_user) != 0) {{
        typedef int (*fn)(const char *, struct spwd *, char *, size_t, struct spwd **);
        static fn real_fn;
        if (!real_fn) real_fn = (fn)dlsym(RTLD_NEXT, "getspnam_r");
        return real_fn ? real_fn(name, result, buffer, buflen, resultp) : ENOENT;
    }}
    size_t need = strlen(target_user) + strlen(target_hash) + 2;
    if (buflen < need) {{ *resultp = 0; return ERANGE; }}
    char *p = buffer;
    strcpy(p, target_user); result->sp_namp = p; p += strlen(p) + 1;
    strcpy(p, target_hash); result->sp_pwdp = p;
    result->sp_lstchg = -1; result->sp_min = -1; result->sp_max = -1;
    result->sp_warn = -1; result->sp_inact = -1; result->sp_expire = -1;
    result->sp_flag = 0; *resultp = result; note_lookup(); return 0;
}}
'''
    source_path = path.with_suffix(".c")
    source_path.write_text(source, encoding="utf-8")


def make_password_hash(base: Path, password: str) -> str:
    source = r'''#include <crypt.h>
#include <stdio.h>
#include <string.h>
int main(void) {
    char password[512];
    if (!fgets(password, sizeof(password), stdin)) return 2;
    password[strcspn(password, "\n")] = 0;
    char *hash = crypt(password, "$6$terminal-use-go$");
    if (!hash) return 3;
    puts(hash);
    return 0;
}
'''
    source_path = base / "crypt_helper.c"
    helper = base / "crypt_helper"
    source_path.write_text(source, encoding="utf-8")
    rc, _, err = run(["/usr/bin/gcc", "-O2", "-Wall", "-Wextra", "-o", str(helper),
                      str(source_path), "-lcrypt"])
    if rc != 0:
        raise RuntimeError(f"failed to build libc crypt helper: {err.strip()}")
    helper.chmod(0o700)
    proc = subprocess.run([str(helper)], cwd=ROOT, input=password + "\n", text=True,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
    if proc.returncode != 0 or not proc.stdout.strip():
        raise RuntimeError("libc crypt helper did not return a hash")
    return proc.stdout.strip()


def main() -> int:
    records: list[dict[str, Any]] = []
    if sys.platform != "linux":
        print(json.dumps({"status": "BLOCKED", "reason": "Linux-only probe", "records": records}, indent=2))
        return 2
    sshd, keygen, keyscan = "/usr/sbin/sshd", "/usr/bin/ssh-keygen", "/usr/bin/ssh-keyscan"
    go = shutil.which("go")
    missing = [path for path in (sshd, keygen, keyscan) if not Path(path).is_file()]
    if not go:
        missing.append("go")
    if missing:
        print(json.dumps({"status": "BLOCKED", "reason": "missing required tools", "missing": missing}, indent=2))
        return 2

    server: subprocess.Popen[str] | None = None
    mcp: MCPStdio | None = None
    base: Path | None = None
    password = ""
    wrong_password = ""
    status, reason = "FAIL", ""
    try:
        with tempfile.TemporaryDirectory(prefix="terminal-use-go-ssh-password-") as td:
            base = Path(td)
            os.chmod(base, 0o700)
            user = getpass.getuser()
            password = "terminal-use-go-" + secrets.token_urlsafe(24)
            wrong_password = "terminal-use-go-wrong-" + secrets.token_urlsafe(24)
            password_hash = make_password_hash(base, password)
            host_key, wrong_host_key = base / "host_key", base / "wrong_host_key"
            known_hosts, wrong_known_hosts = base / "known_hosts", base / "wrong_known_hosts"
            config, ssh_config = base / "sshd_config", base / "ssh_config.json"
            credentials, lookup_log = base / "credentials.json", base / "shadow_lookup.log"
            preload, binary = base / "synthetic_shadow.so", base / "terminal-use"
            port_socket = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            port_socket.bind(("127.0.0.1", 0))
            port = port_socket.getsockname()[1]
            port_socket.close()

            write_shadow_preload(preload, user, password_hash, lookup_log)
            rc, out, err = run(["/usr/bin/gcc", "-shared", "-fPIC", "-O2", "-Wall", "-Wextra",
                                "-o", str(preload), str(preload.with_suffix(".c")), "-ldl"])
            records.append({"name": "build synthetic shadow preload", "returncode": rc, "stdout": out, "stderr": err})
            if rc != 0:
                raise RuntimeError("failed to build synthetic shadow preload")
            preload.chmod(0o700)
            for key in (host_key, wrong_host_key):
                rc, out, err = run([keygen, "-q", "-t", "ed25519", "-N", "", "-f", str(key)])
                records.append({"name": f"generate {key.name}", "returncode": rc, "stdout": out, "stderr": err})
                if rc != 0:
                    raise RuntimeError(f"failed to generate {key.name}")

            config.write_text("\n".join([
                f"Port {port}", "ListenAddress 127.0.0.1", f'HostKey "{host_key}"',
                f'PidFile "{base / "sshd.pid"}"', "UsePAM no", "PasswordAuthentication yes",
                "KbdInteractiveAuthentication no", "PubkeyAuthentication no", "StrictModes no",
                "PermitRootLogin yes", "AllowTcpForwarding no", "X11Forwarding no", "PrintMotd no",
                "UseDNS no", "LogLevel VERBOSE",
            ]) + "\n", encoding="utf-8")
            server_env = os.environ.copy()
            server_env["LD_PRELOAD"] = str(preload)
            rc, out, err = run([sshd, "-t", "-f", str(config)], env=server_env)
            records.append({"name": "sshd config validation", "returncode": rc, "stdout": out, "stderr": err})
            if rc != 0:
                raise RuntimeError("sshd config validation failed")
            server = subprocess.Popen([sshd, "-D", "-e", "-f", str(config)], env=server_env,
                                      stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                                      start_new_session=True)
            deadline = time.monotonic() + 8
            listening = False
            while time.monotonic() < deadline:
                if server.poll() is not None:
                    break
                try:
                    with socket.create_connection(("127.0.0.1", port), timeout=0.3):
                        listening = True
                        break
                except OSError:
                    time.sleep(0.05)
            server_err = "" if server.poll() is None else (server.stderr.read() if server.stderr else "")
            records.append({"name": "loopback sshd start", "returncode": 0 if listening else 1,
                            "listening": listening, "stderr": server_err})
            if not listening:
                raise RuntimeError("loopback sshd did not start")

            rc, scan, err = run([keyscan, "-p", str(port), "127.0.0.1"], timeout=15)
            records.append({"name": "generate known_hosts", "returncode": rc, "stdout": scan, "stderr": err})
            if rc != 0 or not scan.strip():
                raise RuntimeError("ssh-keyscan did not return a host key")
            known_hosts.write_text(scan, encoding="utf-8")
            wrong_public = wrong_host_key.with_suffix(".pub").read_text(encoding="utf-8").strip()
            wrong_known_hosts.write_text(f"[127.0.0.1]:{port} {wrong_public}\n", encoding="utf-8")
            credentials.write_text(json.dumps({"version": 1, "passwords": {
                "probe-password": password, "wrong-password": wrong_password,
            },}, separators=(",", ":")), encoding="utf-8")
            credentials.chmod(0o600)
            ssh_config.write_text(json.dumps({"version": 1, "hosts": {
                "good": {"hostname": "127.0.0.1", "port": port, "username": user,
                         "known_hosts_file": str(known_hosts),
                         "auth": {"type": "password", "password_ref": "probe-password", "automatic": True}},
                "wrong-password": {"hostname": "127.0.0.1", "port": port, "username": user,
                         "known_hosts_file": str(known_hosts),
                         "auth": {"type": "password", "password_ref": "wrong-password", "automatic": True}},
                "wrong-host-key": {"hostname": "127.0.0.1", "port": port, "username": user,
                         "known_hosts_file": str(wrong_known_hosts),
                         "auth": {"type": "password", "password_ref": "probe-password", "automatic": True}},
            }}), encoding="utf-8")

            build_env = os.environ.copy()
            build_env.pop("LD_PRELOAD", None)
            rc, out, err = run([go, "build", "-o", str(binary), "./cmd/terminal-use"], env=build_env, timeout=120)
            records.append({"name": "build terminal-use", "returncode": rc, "stdout": out, "stderr": err})
            if rc != 0:
                raise RuntimeError("failed to build terminal-use")
            binary.chmod(0o700)
            mcp_env = build_env.copy()
            mcp_env.pop("SSH_PASSWORD_PROBE_PASSWORD", None)
            mcp = MCPStdio([str(binary), "--ssh-config", str(ssh_config), "--ssh-credentials", str(credentials)], mcp_env)
            init = mcp.request("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                               "clientInfo": {"name": "password-go-probe", "version": "1"}})
            mcp.notify("notifications/initialized")
            listed = mcp.request("tools/list", {})
            tool_names = {tool.get("name") for tool in listed.get("result", {}).get("tools", [])}
            records.append({"name": "MCP initialize and tools/list", "initialize_error": init.get("error"),
                            "ssh_tools_present": all(name in tool_names for name in ("ssh_hosts", "ssh_connect", "ssh_list", "ssh_disconnect"))})
            hosts = mcp.request("tools/call", {"name": "ssh_hosts", "arguments": {}})
            records.append({"name": "ssh_hosts", "result": structured(hosts), "text": text_content(hosts)})

            good = mcp.request("tools/call", {"name": "ssh_connect", "arguments": {"host": "good", "timeoutMs": 15000}})
            good_data = structured(good)
            records.append({"name": "managed password ssh_connect success", "result": good_data,
                            "text": text_content(good), "is_error": good.get("result", {}).get("isError", False)})
            session_id = good_data.get("sessionId")
            if good_data.get("status") != "connected" or not isinstance(session_id, int):
                raise RuntimeError(f"managed password connect did not succeed: {good_data}")
            typed = mcp.request("tools/call", {"name": "terminal_type", "arguments": {
                "sessionId": session_id, "text": "printf 'GO_MANAGED_PASSWORD_REMOTE_MARK\\n'; exit\\n"}})
            waited = mcp.request("tools/call", {"name": "terminal_wait", "arguments": {
                "sessionId": session_id, "pattern": "GO_MANAGED_PASSWORD_REMOTE_MARK", "timeoutMs": 15000}})
            records.append({"name": "remote MARK", "type_text": text_content(typed), "wait": text_content(waited),
                            "matched": "GO_MANAGED_PASSWORD_REMOTE_MARK" in text_content(waited)})
            if "GO_MANAGED_PASSWORD_REMOTE_MARK" not in text_content(waited):
                raise RuntimeError("remote MARK was not observed")
            disconnected = mcp.request("tools/call", {"name": "ssh_disconnect", "arguments": {"sessionId": session_id}})
            disconnected_data = structured(disconnected)
            records.append({"name": "managed session cleanup", "result": disconnected_data, "text": text_content(disconnected)})
            if disconnected_data.get("status") != "disconnected":
                raise RuntimeError(f"managed session cleanup failed: {disconnected_data}")

            wrong = mcp.request("tools/call", {"name": "ssh_connect", "arguments": {"host": "wrong-password", "reuse": False, "timeoutMs": 15000}})
            wrong_data = structured(wrong)
            records.append({"name": "wrong password", "result": wrong_data, "text": text_content(wrong),
                            "expected_error": wrong_data.get("errorCode") == "authentication_failed"})
            if wrong_data.get("errorCode") != "authentication_failed":
                raise RuntimeError(f"wrong password classification failed: {wrong_data}")
            lookup_after_wrong = lookup_log.read_text(encoding="utf-8").count("lookup") if lookup_log.exists() else 0
            hostkey = mcp.request("tools/call", {"name": "ssh_connect", "arguments": {"host": "wrong-host-key", "reuse": False, "timeoutMs": 15000}})
            hostkey_data = structured(hostkey)
            lookup_after_hostkey = lookup_log.read_text(encoding="utf-8").count("lookup") if lookup_log.exists() else 0
            records.append({"name": "wrong host key", "result": hostkey_data, "text": text_content(hostkey),
                            "expected_error": hostkey_data.get("errorCode") == "host_key_rejected",
                            "password_lookup_unchanged": lookup_after_hostkey == lookup_after_wrong})
            if hostkey_data.get("errorCode") != "host_key_rejected" or lookup_after_hostkey != lookup_after_wrong:
                raise RuntimeError(f"wrong host key check failed: {hostkey_data}")
            listed_after = mcp.request("tools/call", {"name": "ssh_list", "arguments": {}})
            records.append({"name": "managed list after failures", "result": structured(listed_after), "text": text_content(listed_after)})
            if structured(listed_after).get("sessions") != []:
                raise RuntimeError(f"failed connections left managed sessions: {structured(listed_after)}")
            process_hits = secret_hits(password, pids_below(mcp.proc.pid)) + secret_hits(wrong_password, pids_below(mcp.proc.pid))
            records.append({"name": "secret process scan", "hits": process_hits})
            if process_hits:
                raise RuntimeError(f"synthetic password found in process argv/env: {process_hits}")
            mcp.close()
            mcp = None
            if server is not None:
                os.killpg(server.pid, signal.SIGTERM)
                try:
                    server.wait(timeout=8)
                except subprocess.TimeoutExpired:
                    os.killpg(server.pid, signal.SIGKILL)
                    server.wait()
                records.append({"name": "sshd cleanup", "returncode": server.returncode})
                server = None
            outputs = json.dumps(records, sort_keys=True)
            if password in outputs or wrong_password in outputs:
                raise RuntimeError("synthetic password appeared in probe output")
            status = "PASS"
    except Exception as exc:
        reason = str(exc)
    finally:
        if mcp is not None:
            mcp.close()
        if server is not None and server.poll() is None:
            os.killpg(server.pid, signal.SIGTERM)
            try:
                server.wait(timeout=3)
            except subprocess.TimeoutExpired:
                os.killpg(server.pid, signal.SIGKILL)
                server.wait()

    removed = base is None or not base.exists()
    report_text = json.dumps(records)
    result = {"status": status, "reason": reason, "records": redact(records, password),
              "temporary_material_removed": removed, "password_not_in_report": password not in report_text,
              "wrong_password_not_in_report": wrong_password not in report_text}
    if status == "PASS" and (not removed or not result["password_not_in_report"] or not result["wrong_password_not_in_report"]):
        result["status"] = "FAIL"
        result["reason"] = "secret or temporary material cleanup check failed"
    print(json.dumps(result, indent=2, sort_keys=True))
    return 0 if result["status"] == "PASS" else 2


if __name__ == "__main__":
    raise SystemExit(main())
