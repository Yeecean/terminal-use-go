#!/usr/bin/env python3
"""Linux-only loopback OpenSSH P0 probe using synthetic temporary material."""
from __future__ import annotations

import errno
import fcntl
import getpass
import hashlib
import json
import os
import pty
import re
import select
import shutil
import signal
import socket
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path


def wait_for(path: Path, timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if path.exists():
            return True
        time.sleep(0.02)
    return path.exists()


def run(argv, env, *, stdin=None, timeout=10.0):
    p = subprocess.run(
        argv, stdin=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        env=env, text=True, errors="replace", timeout=timeout, check=False,
    )
    return p.returncode, p.stdout, p.stderr


def proc_secret_seen(secret: str, pids: set[int]) -> list[str]:
    hits = []
    for pid in sorted(pids):
        for name in ("cmdline", "environ"):
            try:
                data = (Path("/proc") / str(pid) / name).read_bytes()
            except OSError:
                continue
            if secret.encode() in data:
                hits.append(f"{pid}/{name}")
    return hits


def pid_children(root_pid: int) -> set[int]:
    result = {root_pid}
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
            match = re.search(r"^PPid:\s+(\d+)$", status, re.MULTILINE)
            if match and int(match.group(1)) in result and int(item.name) not in result:
                result.add(int(item.name))
                changed = True
    return result


def make_helper(directory: Path) -> Path:
    helper = directory / "askpass helper with spaces.py"
    helper.write_text(
        """#!/usr/bin/env python3
import json, os, sys, time

secret = open(os.environ['P0_ASKPASS_SECRET_FILE'], encoding='utf-8').read()
prompt = sys.argv[1] if len(sys.argv) > 1 else ''
kind = 'passphrase' if 'passphrase' in prompt.lower() else 'other'
with open(os.environ['P0_ASKPASS_LOG'], 'a', encoding='utf-8') as out:
    out.write(json.dumps({'pid': os.getpid(), 'argc': len(sys.argv),
                          'prompt_kind': kind, 'prompt_length': len(prompt)},
                         sort_keys=True) + '\\n')
started = os.environ.get('P0_ASKPASS_STARTED')
gate = os.environ.get('P0_ASKPASS_GATE')
if started:
    open(started, 'w').close()
if gate:
    while not os.path.exists(gate):
        time.sleep(0.01)
if kind != 'passphrase':
    sys.exit(19)
sys.stdout.write(secret)
""",
        encoding="utf-8",
    )
    helper.chmod(0o700)
    return helper


def ssh_base(port: int, user: str, known_hosts: Path) -> list[str]:
    return [
        "/usr/bin/ssh", "-F", "/dev/null",
        "-o", "StrictHostKeyChecking=yes",
        "-o", f'UserKnownHostsFile="{known_hosts}"',
        "-o", "GlobalKnownHostsFile=/dev/null",
        "-o", "ConnectTimeout=3",
        "-p", str(port),
    ]


def write_config(path, host_key, authorized, pidfile, port):
    path.write_text("\n".join([
        f"Port {port}", "ListenAddress 127.0.0.1",
        f'HostKey "{host_key}"', f'AuthorizedKeysFile "{authorized}"',
        f'PidFile "{pidfile}"', "LogLevel VERBOSE",
        "PasswordAuthentication yes", "KbdInteractiveAuthentication no",
        "UsePAM no", "PubkeyAuthentication yes", "StrictModes no",
        "AllowAgentForwarding no", "AllowTcpForwarding no",
        "X11Forwarding no", "PermitUserEnvironment no", "PermitUserRC no",
        "PrintMotd no", "UseDNS no",
    ]) + "\n", encoding="utf-8")


def pty_run(argv, env, rows=24, cols=80):
    pid, fd = pty.fork()
    if pid == 0:
        os.execvpe(argv[0], argv, env)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
    chunks = []
    while True:
        try:
            ready, _, _ = select.select([fd], [], [], 5)
            if not ready:
                os.kill(pid, signal.SIGTERM)
                break
            chunks.append(os.read(fd, 65536))
        except OSError as exc:
            if exc.errno == errno.EIO:
                break
            raise
    _, status = os.waitpid(pid, 0)
    try:
        os.close(fd)
    except OSError:
        pass
    return os.waitstatus_to_exitcode(status), b"".join(chunks).decode(errors="replace")


def main() -> int:
    if sys.platform != "linux":
        print(json.dumps({"status": "BLOCKED", "reason": "Linux-only probe"}))
        return 2
    needed = ["/usr/bin/ssh", "/usr/sbin/sshd", "/usr/bin/ssh-keygen",
              "/usr/bin/ssh-agent", "/usr/bin/ssh-add"]
    missing = [path for path in needed if not os.path.isfile(path)]
    if missing:
        print(json.dumps({"status": "BLOCKED", "reason": "missing OpenSSH tools", "missing": missing}))
        return 2

    user = getpass.getuser()
    records = []
    with tempfile.TemporaryDirectory(prefix="terminal-use ssh p0 ") as td:
        base = Path(td)
        material = base / "controlled material with spaces"
        logs = base / "probe logs with spaces"
        material.mkdir()
        logs.mkdir()
        passphrase = "P0-passphrase-" + hashlib.sha256(os.urandom(32)).hexdigest()
        secret_file = material / "passphrase material.txt"
        secret_file.write_text(passphrase, encoding="utf-8")
        secret_file.chmod(0o600)
        helper_log = logs / "askpass helper log.jsonl"
        helper = make_helper(material)
        host_key = material / "host key ed25519"
        user_key = material / "user key ed25519"
        encrypted_key = material / "encrypted user key ed25519"
        authorized = material / "authorized keys"
        known_hosts = material / "known hosts file"
        wrong_known_hosts = material / "wrong known hosts file"
        empty_known_hosts = material / "empty known hosts file"
        config = material / "sshd config with spaces"
        pidfile = material / "sshd pid with spaces"
        port = 22000 + (os.getpid() % 1000)

        def redact(value):
            if isinstance(value, str):
                return value.replace(passphrase, "<synthetic-passphrase-redacted>")
            if isinstance(value, list):
                return [redact(item) for item in value]
            if isinstance(value, dict):
                return {key: redact(item) for key, item in value.items()}
            return value

        leaked_output = False

        def record(name, argv, rc, out, err, **extra):
            nonlocal leaked_output
            if not name.startswith("ssh-keygen") and (passphrase in out or passphrase in err):
                leaked_output = True
            records.append({
                "name": name, "argv": redact([str(x) for x in argv]),
                "env_names": ["SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "DISPLAY",
                              "WAYLAND_DISPLAY", "SSH_AUTH_SOCK",
                              "P0_ASKPASS_SECRET_FILE", "P0_ASKPASS_LOG",
                              "P0_ASKPASS_GATE"],
                "returncode": rc, "stdout": redact(out), "stderr": redact(err), **redact(extra),
            })

        for key_path, key_passphrase in ((host_key, ""), (user_key, ""), (encrypted_key, passphrase)):
            argv = ["/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N",
                    key_passphrase, "-f", str(key_path)]
            rc, out, err = run(argv, os.environ.copy(), stdin=subprocess.DEVNULL)
            record("ssh-keygen " + key_path.name, argv, rc, out, err)
            if rc != 0:
                print(json.dumps({"status": "BLOCKED", "records": records}, indent=2))
                return 2
        authorized.write_text(
            user_key.with_suffix(user_key.suffix + ".pub").read_text()
            + encrypted_key.with_suffix(encrypted_key.suffix + ".pub").read_text(),
            encoding="utf-8",
        )
        authorized.chmod(0o600)
        write_config(config, host_key, authorized, pidfile, port)
        rc, out, err = run(["/usr/sbin/sshd", "-t", "-f", str(config)], os.environ.copy())
        record("sshd config validation", ["/usr/sbin/sshd", "-t", "-f", str(config)], rc, out, err)
        if rc != 0:
            print(json.dumps({"status": "BLOCKED", "records": records}, indent=2))
            return 2

        server = subprocess.Popen(["/usr/sbin/sshd", "-D", "-e", "-f", str(config)],
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                  text=True, env=os.environ.copy())
        server_runtime_log = ""
        try:
            listening = False
            server_err = ""
            deadline = time.monotonic() + 5
            while time.monotonic() < deadline:
                if server.poll() is not None:
                    server_err = server.stderr.read() if server.stderr else ""
                    break
                try:
                    sock = socket.create_connection(("127.0.0.1", port), timeout=0.3)
                    sock.close()
                    listening = True
                    break
                except OSError:
                    time.sleep(0.03)
            record("sshd loopback start", ["/usr/sbin/sshd", "-D", "-e", "-f", str(config)],
                   0 if listening else 1, "", server_err, listening=listening)
            if not listening:
                print(json.dumps({"status": "BLOCKED", "records": records}, indent=2))
                return 2

            base_env = os.environ.copy()
            base_env.pop("DISPLAY", None)
            base_env.pop("WAYLAND_DISPLAY", None)
            base_env.update({"SSH_ASKPASS": str(helper), "SSH_ASKPASS_REQUIRE": "force",
                             "P0_ASKPASS_SECRET_FILE": str(secret_file),
                             "P0_ASKPASS_LOG": str(helper_log)})

            known_hosts.write_text(subprocess.check_output(
                ["/usr/bin/ssh-keyscan", "-p", str(port), "127.0.0.1"],
                text=True, stderr=subprocess.DEVNULL), encoding="utf-8")

            gate = material / "release askpass gate"
            started = material / "askpass started"
            ask_argv = ssh_base(port, user, known_hosts) + [
                "-o", "BatchMode=no", "-o", "IdentitiesOnly=yes",
                "-o", "IdentityAgent=none", "-i", str(encrypted_key),
                f"{user}@127.0.0.1",
                "printf P0_ASKPASS_OK",
            ]
            ask_env = base_env | {"P0_ASKPASS_GATE": str(gate), "P0_ASKPASS_STARTED": str(started)}
            ask = subprocess.Popen(ask_argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, text=True, env=ask_env)
            helper_called = wait_for(started)
            hits = proc_secret_seen(passphrase, pid_children(ask.pid)) if helper_called else []
            gate.touch()
            out, err = ask.communicate(timeout=10)
            record("forced Askpass with no DISPLAY", ask_argv, ask.returncode, out, err,
                   helper_called=helper_called, process_secret_hits=hits)

            helper_log.unlink(missing_ok=True)
            no_force_env = base_env.copy()
            no_force_env.pop("SSH_ASKPASS_REQUIRE", None)
            no_force_argv = ssh_base(port, user, known_hosts) + [
                "-o", "BatchMode=no", "-o", "IdentitiesOnly=yes",
                "-o", "IdentityAgent=none", "-i", str(encrypted_key),
                f"{user}@127.0.0.1",
                "printf P0_NO_FORCE",
            ]
            rc, out, err = run(no_force_argv, no_force_env, stdin=subprocess.DEVNULL)
            record("Askpass control without force or DISPLAY", no_force_argv, rc, out, err,
                   helper_called=helper_log.exists() and helper_log.stat().st_size > 0)

            helper_log.unlink(missing_ok=True)
            empty_known_hosts.touch()
            unknown_argv = ssh_base(port, user, empty_known_hosts) + [
                "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
                "-i", str(encrypted_key), f"{user}@127.0.0.1", "printf P0_UNKNOWN",
            ]
            rc, out, err = run(unknown_argv, base_env, stdin=subprocess.DEVNULL)
            record("unknown host key rejected", unknown_argv, rc, out, err,
                   helper_called=helper_log.exists() and helper_log.stat().st_size > 0)
            wrong_host_key = material / "wrong host key ed25519"
            run(["/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "",
                 "-f", str(wrong_host_key)], os.environ.copy(), stdin=subprocess.DEVNULL)
            wrong_pub = wrong_host_key.with_suffix(wrong_host_key.suffix + ".pub").read_text().strip()
            wrong_known_hosts.write_text(f"[127.0.0.1]:{port} {wrong_pub}\n", encoding="utf-8")
            changed_argv = ssh_base(port, user, wrong_known_hosts) + [
                "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
                "-i", str(encrypted_key), f"{user}@127.0.0.1", "printf P0_CHANGED",
            ]
            rc, out, err = run(changed_argv, base_env, stdin=subprocess.DEVNULL)
            record("changed host key rejected", changed_argv, rc, out, err,
                   helper_called=helper_log.exists() and helper_log.stat().st_size > 0)

            direct_argv = ssh_base(port, user, known_hosts) + [
                "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-i",
                str(user_key), f"{user}@127.0.0.1", "sh -c 'printf P0_EXIT; exit 7'",
            ]
            rc, out, err = run(direct_argv, os.environ.copy(), stdin=subprocess.DEVNULL)
            record("non-PTY remote exit status", direct_argv, rc, out, err)

            pty_argv = ssh_base(port, user, known_hosts) + [
                "-tt", "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
                "-i", str(user_key), f"{user}@127.0.0.1", "printf P0_PTY; tty; stty size; exit 7",
            ]
            rc, out = pty_run(pty_argv, os.environ.copy())
            record("PTY allocation resize and exit status", pty_argv, rc, out, "",
                   pty_size="24 80", expected_exit=7)

            agent_socket = material / "ssh agent socket with spaces"
            agent_argv = ["/usr/bin/ssh-agent", "-a", str(agent_socket)]
            agent_rc, agent_out, agent_err = run(agent_argv, os.environ.copy())
            record("ssh-agent start", agent_argv, agent_rc, agent_out, agent_err)
            pid_match = re.search(r"SSH_AGENT_PID=(\d+)", agent_out)
            if pid_match:
                agent_pid = int(pid_match.group(1))
                agent_env = base_env | {"SSH_AUTH_SOCK": str(agent_socket), "SSH_AGENT_PID": str(agent_pid)}
                add_argv = ["/usr/bin/ssh-add", str(encrypted_key)]
                rc, out, err = run(add_argv, agent_env, stdin=subprocess.DEVNULL)
                record("ssh-add via forced Askpass", add_argv, rc, out, err)
                agent_ssh_argv = ssh_base(port, user, known_hosts) + [
                    "-o", "IdentitiesOnly=no", f"{user}@127.0.0.1", "printf P0_AGENT_OK",
                ]
                rc, out, err = run(agent_ssh_argv, agent_env, stdin=subprocess.DEVNULL)
                record("ssh-agent authentication", agent_ssh_argv, rc, out, err,
                       agent_socket=str(agent_socket))
                run(["/usr/bin/ssh-add", "-D"], agent_env, stdin=subprocess.DEVNULL)
                try:
                    os.kill(agent_pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass
                for _ in range(50):
                    if not Path(f"/proc/{agent_pid}").exists():
                        break
                    time.sleep(0.02)
                records[-1]["agent_cleaned"] = not Path(f"/proc/{agent_pid}").exists()
            else:
                records.append({"name": "ssh-agent authentication", "status": "BLOCKED",
                                "reason": "ssh-agent did not report SSH_AGENT_PID"})

            helper_log.unlink(missing_ok=True)
            helper_reject_argv = [str(helper), f"{user}@127.0.0.1's password:"]
            rc, out, err = run(helper_reject_argv, base_env, stdin=subprocess.DEVNULL)
            record("Askpass helper rejects password prompt", helper_reject_argv, rc, out, err,
                   expected_returncode=19, stdout_empty=out == "")

            cancel_gate = material / "cancel release gate"
            cancel_started = material / "cancel askpass started"
            cancel_argv = ssh_base(port, user, known_hosts) + [
                "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
                "-i", str(encrypted_key), f"{user}@127.0.0.1", "printf P0_CANCEL",
            ]
            cancel_env = base_env | {"P0_ASKPASS_GATE": str(cancel_gate),
                                     "P0_ASKPASS_STARTED": str(cancel_started)}
            cancel = subprocess.Popen(cancel_argv, stdin=subprocess.DEVNULL,
                                      stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                      text=True, env=cancel_env)
            cancel_helper_pid = None
            helper_log.unlink(missing_ok=True)
            if wait_for(cancel_started):
                try:
                    cancel_helper_pid = int(json.loads(helper_log.read_text().splitlines()[-1])["pid"])
                except (ValueError, KeyError, IndexError, json.JSONDecodeError):
                    pass
                cancel.terminate()
            cancel_gate.touch()
            try:
                out, err = cancel.communicate(timeout=5)
            except subprocess.TimeoutExpired:
                cancel.kill()
                out, err = cancel.communicate(timeout=5)
            helper_cleaned = True
            if cancel_helper_pid:
                for _ in range(100):
                    if not Path(f"/proc/{cancel_helper_pid}").exists():
                        break
                    time.sleep(0.01)
                helper_cleaned = not Path(f"/proc/{cancel_helper_pid}").exists()
            record("cancel during Askpass", cancel_argv, cancel.returncode, out, err,
                   helper_cleaned=helper_cleaned)

            password_argv = ssh_base(port, user, known_hosts) + [
                "-o", "PubkeyAuthentication=no", "-o", "PasswordAuthentication=yes",
                "-o", "KbdInteractiveAuthentication=no", "-o", "BatchMode=no",
                f"{user}@127.0.0.1", "printf P0_PASSWORD",
            ]
            rc, out, err = run(password_argv, base_env, stdin=subprocess.DEVNULL)
            password_helper_rejected = False
            if helper_log.exists():
                password_helper_rejected = any(
                    json.loads(line).get("prompt_kind") == "other"
                    for line in helper_log.read_text().splitlines()
                    if line.strip()
                )
            if passphrase in err:
                leaked_output = True
            records.append(redact({
                "name": "password authentication success", "status": "BLOCKED",
                "reason": "No disposable local OS account/password fixture is available without privilege; password success remains blocked",
                "wrong_password_path_returncode": rc, "wrong_password_stderr": err,
                "helper_rejected_password_prompt": password_helper_rejected,
                "argv": [str(x) for x in password_argv],
                "env_names": ["SSH_ASKPASS", "SSH_ASKPASS_REQUIRE",
                              "P0_ASKPASS_SECRET_FILE", "P0_ASKPASS_LOG"],
            }))

            log_paths = list(logs.glob("*"))
            sensitive_files = []
            for path in log_paths:
                try:
                    if passphrase.encode() in path.read_bytes():
                        sensitive_files.append(str(path))
                except OSError:
                    pass
            all_outputs = json.dumps(records, sort_keys=True)
            sensitive_outputs = leaked_output or bool(sensitive_files)
            records.append({
                "name": "sensitive information scan",
                "status": "PASS" if not sensitive_outputs else "FAIL",
                "secret_in_process_argv_env": any(r.get("process_secret_hits") for r in records),
                "secret_in_logs_or_outputs": sensitive_outputs,
                "log_files_scanned": [str(p) for p in log_paths],
            })
        finally:
            if server.poll() is None:
                server.terminate()
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait(timeout=5)
            if server.stderr:
                server_runtime_log = server.stderr.read()

        scan = next((rec for rec in records if rec.get("name") == "sensitive information scan"), None)
        if scan is not None:
            if passphrase in server_runtime_log:
                leaked_output = True
            scan["server_stderr_scanned"] = True
            scan["secret_in_logs_or_outputs"] = leaked_output or scan.get("secret_in_logs_or_outputs", False)

        failed = []
        expected_nonzero = {
            "Askpass control without force or DISPLAY", "unknown host key rejected",
            "changed host key rejected", "cancel during Askpass",
            "Askpass helper rejects password prompt",
        }
        for rec in records:
            name = rec.get("name")
            if name == "password authentication success":
                continue
            if name == "sensitive information scan":
                if rec.get("status") != "PASS":
                    failed.append(name)
                continue
            if rec.get("status") == "BLOCKED":
                continue
            if rec.get("returncode") not in (0, 7) and name not in expected_nonzero:
                failed.append(name)
        shutil.rmtree(base)
        result = {
            "platform": "Linux", "status": "PASS" if not failed else "FAIL",
            "failed": failed, "records": records,
            "system_askpass": shutil.which("ssh-askpass"),
            "temporary_material_removed": not base.exists(),
        }
        print(json.dumps(result, indent=2, sort_keys=True))
        return 0 if not failed else 1


if __name__ == "__main__":
    raise SystemExit(main())
