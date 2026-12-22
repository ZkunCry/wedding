"""Restricted SSH entry point. Read deployment metadata and a short-lived GHCR token on stdin."""
from contextlib import closing
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
from urllib.error import URLError
from urllib.request import urlopen

IMAGE = "ghcr.io/zkuncry/wedding"
STATE = Path("/var/lib/wedding-deploy")
DATABASE = Path("/var/lib/wedding/wedding.db")
CURRENT = "wedding:local"
PREVIOUS = "wedding:previous"
CANDIDATE = "wedding:candidate"


def run(*args, **kwargs):
    return subprocess.check_output(args, timeout=180, **kwargs).decode().strip()


def main_head():
    return run("git", "ls-remote", "--exit-code", "https://github.com/ZkunCry/wedding.git", "refs/heads/main").split()[0]


def read_request(stream):
    def field(pattern, limit):
        raw = stream.readline(limit + 2)
        if not raw.endswith("\n") or len(raw) > limit + 1 or not re.fullmatch(pattern, raw[:-1]):
            raise ValueError("Invalid deployment request")
        return raw[:-1]

    sha = field("[a-f0-9]{40}", 40)
    digest = field("sha256:[a-f0-9]{64}", 71)
    actor = field(r"[a-zA-Z0-9][a-zA-Z0-9-]*(?:\[bot\])?", 100)
    token = field(r"[A-Za-z0-9_.-]{20,}", 4096)
    return sha, digest, actor, token


def pull(sha, digest, actor, token):
    image = IMAGE + "@" + digest
    with tempfile.TemporaryDirectory(dir="/run", prefix="wedding-ghcr-") as config:
        # Keep the read-only workflow token out of command arguments, logs and permanent files.
        run("docker", "--config", config, "login", "ghcr.io", "-u", actor,
            "--password-stdin", input=token.encode())
        run("docker", "--config", config, "pull", "--platform=linux/amd64", image)
    try:
        info = json.loads(run("docker", "image", "inspect", image))[0]
        if info["Config"]["Labels"].get("org.opencontainers.image.revision") != sha:
            raise ValueError("Image revision mismatch")
        if info["Config"]["User"] != "18427:18427" or info["Config"].get("Volumes"):
            raise ValueError("Unexpected image configuration")
        run("docker", "tag", image, CANDIDATE)
    finally:
        subprocess.run(["docker", "image", "rm", image], check=False, timeout=30)


def snapshot():
    with closing(sqlite3.connect(DATABASE.as_uri() + "?mode=ro", uri=True)) as db:
        with closing(sqlite3.connect(STATE / "pending.db")) as backup:
            db.backup(backup)
            if backup.execute("PRAGMA integrity_check").fetchone() != ("ok",):
                raise ValueError("Database backup failed")
    os.replace(STATE / "pending.db", STATE / "before-deploy.db")


def check(port, live=False, sha=None):
    for _ in range(100 if live else 12):
        try:
            base = f"http://127.0.0.1:{port}"
            with urlopen(base + "/", timeout=3) as response:
                html = response.read(65536)
                if sha and f"revision {sha}".encode() not in html:
                    raise ValueError("Wrong site revision")
                if b'id="root"' not in html:
                    raise ValueError("Missing React root")
            with urlopen(base + "/api/telegram", timeout=3) as response:
                if not live or json.load(response)["username"] == "WedEugNastBot":
                    return
        except (URLError, TimeoutError, ConnectionError):
            pass
        time.sleep(1)
    raise RuntimeError("Wedding readiness check failed")


def stage(sha):
    cid = run("docker", "run", "--rm", "-d", "--read-only", "--cap-drop=ALL",
              "--security-opt=no-new-privileges", "--pids-limit=96", "--memory=192m",
              "--tmpfs", "/app/.data:uid=18427,gid=18427,mode=0700",
              "-p", "127.0.0.1::8080", "-e", "LISTEN_ADDR=0.0.0.0:8080", CANDIDATE)
    try:
        port = int(run("docker", "port", cid, "8080/tcp").split(":")[-1])
        check(port, sha=sha)
    finally:
        subprocess.run(["docker", "rm", "-f", cid], timeout=20, check=False)


def activate(image, sha=None):
    run("docker", "tag", image, CURRENT)
    run("docker", "compose", "up", "-d", "--no-build", "--pull", "never",
        "--force-recreate", "wedding", "proxy")
    check(18427, live=True, sha=sha)


def rollout(tag):
    snapshot()
    old = run("docker", "image", "inspect", PREVIOUS, "-f", "{{.Id}}") if (STATE / "active").exists() else None
    run("docker", "tag", CURRENT, PREVIOUS)
    try:
        activate(CANDIDATE, tag)
    except Exception:
        (STATE / "failed").write_text(tag)
        print("Restoring previous image", flush=True)
        activate(PREVIOUS)
        raise
    (STATE / "active").write_text(tag)
    if old and old not in [run("docker", "image", "inspect", ref, "-f", "{{.Id}}") for ref in (CURRENT, PREVIOUS)]:
        # Docker refuses to remove an image used by a container or another tag.
        subprocess.run(["docker", "image", "rm", old], check=False, timeout=30)
    print("Deployed", tag)


def main():
    import fcntl
    import signal

    os.umask(0o077)
    os.chdir("/opt/wedding")
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    signal.alarm(20)
    sha, digest, actor, token = read_request(sys.stdin)
    signal.alarm(0)
    with (STATE / "deploy.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if main_head() != sha:
            raise RuntimeError("Only current main may be deployed")
        if shutil.disk_usage(STATE).free < 320 * 1024 * 1024 + DATABASE.stat().st_size:
            raise RuntimeError("Not enough disk space for deployment")
        pull(sha, digest, actor, token)
        try:
            stage(sha)
            if main_head() != sha:
                raise RuntimeError("Newer commit on main")
            rollout(sha)
        finally:
            subprocess.run(["docker", "image", "rm", CANDIDATE], check=False, timeout=30)


if __name__ == "__main__":
    main()
