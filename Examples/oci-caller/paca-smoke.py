#!/usr/bin/env python3
"""An external caller for Paca's OCI runtime-spec surface.

Uses only the documented CLI contract (no Swift internals). Builds a bundle,
runs the create -> start -> state -> exec -> kill -> delete lifecycle, and
checks the observable effects.

    python3 Examples/oci-caller/paca-smoke.py --image tahoe-base
"""
import argparse
import json
import os
import subprocess
import sys
import tempfile
import time
import uuid

def run(paca, *args, check=True):
    result = subprocess.run([paca, *args], capture_output=True, text=True)
    if check and result.returncode != 0:
        sys.exit(f"FAIL: paca {' '.join(args)}\n{result.stdout}{result.stderr}")
    return result

def state(paca, cid):
    text = run(paca, "state", "--format", "json", cid).stdout
    return json.loads(text)

def wait_status(paca, cid, wanted, timeout=90):
    deadline = time.time() + timeout
    while time.time() < deadline:
        current = state(paca, cid)["status"]
        if current == wanted:
            return
        time.sleep(0.5)
    sys.exit(f"FAIL: {cid} did not reach {wanted} (last: {current})")

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--paca", default=".build/release/paca")
    parser.add_argument("--image", default="tahoe-base")
    parser.add_argument("--keep", action="store_true")
    options = parser.parse_args()
    paca = os.path.abspath(options.paca)

    cid = "smoke-" + uuid.uuid4().hex[:8]
    bundle = tempfile.mkdtemp(prefix="paca-bundle-")
    rootfs = os.path.join(bundle, "rootfs")
    os.makedirs(rootfs)
    payload = "payload-" + cid
    with open(os.path.join(rootfs, "payload.txt"), "w") as handle:
        handle.write(payload + "\n")
    config = {
        "ociVersion": "1.0.2",
        "process": {
            "args": ["/bin/sh", "-c", "cat payload.txt; echo guest-wrote > result.txt; exit 7"],
            "cwd": "/",
            "env": ["PATH=/usr/bin:/bin:/usr/sbin:/sbin"],
            "terminal": False,
        },
        "root": {"path": "rootfs", "readonly": False},
        "annotations": {"org.paca.image": options.image},
    }
    with open(os.path.join(bundle, "config.json"), "w") as handle:
        json.dump(config, handle)

    pid_file = os.path.join(bundle, "pid")
    print(f"create {cid}")
    run(paca, "create", "--bundle", bundle, "--pid-file", pid_file, cid)
    assert os.path.exists(pid_file) and int(open(pid_file).read()) > 0, "no pid file"

    first = state(paca, cid)
    assert first["status"] == "created", first
    assert first["id"] == cid and first["bundle"] == os.path.abspath(bundle), first

    print(f"start {cid}")
    run(paca, "start", cid)
    wait_status(paca, cid, "stopped")
    stopped = state(paca, cid)
    assert stopped["pid"] == 0, stopped

    run_dir = os.path.expanduser(os.environ.get("PACA_HOME", "~/.paca"))
    log = os.path.join(run_dir, "runs", cid, "stdout.log")
    text = open(log).read()
    assert payload in text, text
    assert "guest-wrote" in open(os.path.join(rootfs, "result.txt")).read()

    print(f"exec {cid}")
    result = run(paca, "exec", cid, "--", "/bin/sh", "-c", "echo exec-ok")
    assert "exec-ok" in result.stdout, result.stdout

    print(f"delete {cid}")
    run(paca, "delete", "--force", cid)
    assert not os.path.exists(os.path.join(run_dir, "runs", cid)), "run dir remains"

    # kill lifecycle
    kill_id = "kill-" + uuid.uuid4().hex[:8]
    sleeper = tempfile.mkdtemp(prefix="paca-bundle-")
    os.makedirs(os.path.join(sleeper, "rootfs"))
    with open(os.path.join(sleeper, "config.json"), "w") as handle:
        json.dump({
            "ociVersion": "1.0.2",
            "process": {"args": ["/bin/sh", "-c", "sleep 300"], "cwd": "/"},
            "root": {"path": "rootfs"},
            "annotations": {"org.paca.image": options.image},
        }, handle)
    print(f"create/start/kill {kill_id}")
    run(paca, "create", "--bundle", sleeper, kill_id)
    run(paca, "start", kill_id)
    wait_status(paca, kill_id, "running", timeout=30)
    run(paca, "kill", kill_id, "TERM")
    wait_status(paca, kill_id, "stopped", timeout=30)
    run(paca, "delete", "--force", kill_id)

    # --root relocates container state without touching the image home.
    root_dir = tempfile.mkdtemp(prefix="paca-root-")
    try:
        root_id = "root-" + uuid.uuid4().hex[:8]
        print(f"create/list/delete {root_id} with --root")
        run(paca, "--root", root_dir, "create", "--bundle", sleeper, root_id)
        listing = json.loads(
            run(paca, "--root", root_dir, "list", "--format", "json").stdout)
        assert any(entry["id"] == root_id for entry in listing), listing
        run(paca, "--root", root_dir, "delete", "--force", root_id)
        assert os.listdir(os.path.join(root_dir, "runs")) == [], "root state remains"
    finally:
        import shutil
        shutil.rmtree(root_dir, ignore_errors=True)

    if not options.keep:
        import shutil
        shutil.rmtree(bundle, ignore_errors=True)
        shutil.rmtree(sleeper, ignore_errors=True)
    print("PASS")

if __name__ == "__main__":
    main()
