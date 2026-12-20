#!/usr/bin/env python3
"""P0 gate for Linux automatic password authentication.

This gate deliberately refuses to claim success while the managed SSH launcher
cannot invoke the repository askpass helper.  It runs the existing Linux
OpenSSH probe and reports the password result separately from the generic
Askpass checks.
"""
from __future__ import annotations

import argparse
import json
import subprocess
import sys
from pathlib import Path


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--probe", type=Path, default=Path(__file__).with_name("p0_probe.py"))
    args = parser.parse_args()
    if sys.platform != "linux":
        print(json.dumps({"status": "BLOCKED", "reason": "Linux-only P0 gate"}))
        return 2
    proc = subprocess.run(
        [sys.executable, str(args.probe)],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    try:
        report = json.loads(proc.stdout)
    except json.JSONDecodeError:
        print(json.dumps({"status": "BLOCKED", "reason": "p0_probe did not produce JSON", "stderr": proc.stderr[-1000:]}))
        return 2
    password = next((item for item in report.get("records", []) if item.get("name") == "password authentication success"), None)
    if not password or password.get("status") != "PASS":
        print(json.dumps({
            "status": "BLOCKED",
            "reason": "managed ordinary-password acceptance is not proven",
            "probe_status": report.get("status"),
            "password_record": password,
        }, indent=2, sort_keys=True))
        return 2
    print(json.dumps({"status": "PASS", "password_record": password}, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
