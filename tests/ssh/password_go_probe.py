#!/usr/bin/env python3
"""Minimal loopback sshd probe for the Go password backend.

The probe needs a real password for the selected local OS account in
SSH_PASSWORD_PROBE_PASSWORD. It never puts that value in argv or the report.
"""
from __future__ import annotations

import getpass
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


def main() -> int:
    records: list[dict[str, object]] = []
    required = ["/usr/sbin/sshd", "/usr/bin/ssh-keygen", "/usr/bin/ssh-keyscan", "go"]
    missing = [item for item in required if not (shutil.which(item) if not item.startswith("/") else Path(item).is_file())]
    password = os.environ.get("SSH_PASSWORD_PROBE_PASSWORD", "")
    user = os.environ.get("SSH_PASSWORD_PROBE_USER", getpass.getuser())
    server: subprocess.Popen[str] | None = None

    def run(name: str, argv: list[str], *, env: dict[str, str] | None = None, timeout: float = 20) -> tuple[int, str, str]:
        safe_argv = ["<password-redacted>" if value == password and password else value for value in argv]
        try:
            proc = subprocess.run(argv, cwd=ROOT, env=env, text=True, stdout=subprocess.PIPE,
                                  stderr=subprocess.PIPE, timeout=timeout, check=False)
            out, err = proc.stdout, proc.stderr
            records.append({"name": name, "command": safe_argv, "stdout": out, "stderr": err,
                            "returncode": proc.returncode})
            return proc.returncode, out, err
        except Exception as exc:  # record setup failures as command results
            records.append({"name": name, "command": safe_argv, "stdout": "", "stderr": repr(exc),
                            "returncode": None})
            return -1, "", repr(exc)

    if sys.platform != "linux":
        result = {"status": "BLOCKED", "reason": "Linux-only probe", "records": records}
        print(json.dumps(result, indent=2, sort_keys=True))
        return 2
    if missing:
        result = {"status": "BLOCKED", "reason": "missing required tools", "missing": missing, "records": records}
        print(json.dumps(result, indent=2, sort_keys=True))
        return 2
    if not password:
        result = {"status": "BLOCKED", "reason": "SSH_PASSWORD_PROBE_PASSWORD is unset; no OS-account password is available for sshd", "records": records}
        print(json.dumps(result, indent=2, sort_keys=True))
        return 2

    with tempfile.TemporaryDirectory(prefix="terminal-use-go ssh password ") as td:
        base = Path(td)
        host_key = base / "host_key"
        known_hosts = base / "known_hosts"
        config = base / "sshd_config"
        pidfile = base / "sshd.pid"
        port = 22000 + (os.getpid() % 1000)
        run("ssh-keygen host key", ["/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(host_key)])
        config.write_text("\n".join([
            f"Port {port}", "ListenAddress 127.0.0.1", f"HostKey {host_key}", f"PidFile {pidfile}",
            "PasswordAuthentication yes", "KbdInteractiveAuthentication no", "PubkeyAuthentication no",
            "UsePAM yes", "StrictModes no", "PermitRootLogin yes", "AllowTcpForwarding no",
            "X11Forwarding no", "PrintMotd no", "UseDNS no", "LogLevel VERBOSE", "Subsystem sftp internal-sftp",
        ]) + "\n", encoding="utf-8")
        run("sshd config validation", ["/usr/sbin/sshd", "-t", "-f", str(config)])
        server = subprocess.Popen(["/usr/sbin/sshd", "-D", "-e", "-f", str(config)],
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            deadline = time.monotonic() + 5
            while time.monotonic() < deadline:
                with socket.socket() as probe:
                    if probe.connect_ex(("127.0.0.1", port)) == 0:
                        break
                if server.poll() is not None:
                    break
                time.sleep(0.05)
            run("ssh-keyscan host key", ["/usr/bin/ssh-keyscan", "-p", str(port), "127.0.0.1"], timeout=10)
            _, scan_out, _ = records[-1]["returncode"], records[-1]["stdout"], records[-1]["stderr"]
            known_hosts.write_text(scan_out, encoding="utf-8")

            harness_dir = Path(tempfile.mkdtemp(prefix="go-harness-", dir=ROOT / "tests" / "ssh"))
            harness = harness_dir / "main.go"
            harness.write_text(r'''package main
import (
  "context"; "fmt"; "os"; "strings"; "time"
  sshpkg "terminal-use-go/internal/ssh"
)
func main() {
  port := os.Getenv("PROBE_PORT"); known := os.Getenv("PROBE_KNOWN_HOSTS")
  var p int; fmt.Sscanf(port, "%d", &p)
  term, err := sshpkg.StartPasswordClient(context.Background(), sshpkg.PasswordClientOptions{
    Hostname:"127.0.0.1", Port:p, Username:os.Getenv("SSH_PASSWORD_PROBE_USER"),
    Password:os.Getenv("SSH_PASSWORD_PROBE_PASSWORD"), KnownHostsFile:known,
    Timeout:5*time.Second, Cols:80, Rows:24, Scrollback:500,
  }); if err != nil { fmt.Printf("START_ERROR=%v\n", err); os.Exit(10) }
  defer term.Close()
  if err := term.Write(context.Background(), []byte("printf 'GO_PASSWORD_REMOTE_MARK\\n'; exit\\n")); err != nil { fmt.Printf("WRITE_ERROR=%v\n", err); os.Exit(11) }
  ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second); defer cancel()
  outcome, err := term.WaitPattern(ctx, "GO_PASSWORD_REMOTE_MARK")
  fmt.Printf("OUTCOME=%v ERROR=%v\n", outcome, err)
  if err != nil || !strings.Contains(fmt.Sprint(outcome), "GO_PASSWORD_REMOTE_MARK") { os.Exit(12) }
}
''', encoding="utf-8")
            env = os.environ.copy()
            env.update({"PROBE_PORT": str(port), "PROBE_KNOWN_HOSTS": str(known_hosts),
                        "SSH_PASSWORD_PROBE_USER": user, "SSH_PASSWORD_PROBE_PASSWORD": password})
            run("Go StartPasswordClient harness", ["go", "run", str(harness)], env=env, timeout=30)
            status = "PASS" if records[-1]["returncode"] == 0 and "GO_PASSWORD_REMOTE_MARK" in str(records[-1]["stdout"]) else "BLOCKED"
            reason = "" if status == "PASS" else "Go API did not reach remote MARK; inspect harness and sshd output"
            result = {"status": status, "user": user, "port": port, "reason": reason, "records": records}
            print(json.dumps(result, indent=2, sort_keys=True))
            return 0 if status == "PASS" else 2
        finally:
            if server is not None and server.poll() is None:
                server.terminate()
                try:
                    server.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    server.kill(); server.wait()
            records.append({"name": "cleanup", "sshd_returncode": server.returncode if server else None,
                            "temporary_directory_removed": not base.exists(),
                            "harness_directory_removed": not ('harness_dir' in locals() and harness_dir.exists())})
            if 'harness_dir' in locals() and harness_dir.exists():
                shutil.rmtree(harness_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
