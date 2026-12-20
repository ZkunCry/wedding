"""Install the latest successful main build. This file is managed separately from application releases."""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import tarfile
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

REPO = "ZkunCry/wedding"
REPO_ID = 1504578423
API = f"https://api.github.com/repos/{REPO}"
STATE = Path("/var/lib/wedding-deploy")
DATABASE = Path("/var/lib/wedding/wedding.db")
ARCHIVE = "wedding-linux-amd64.tar.gz"
LIMIT = 64 * 1024 * 1024
CURRENT = "wedding:local"
PREVIOUS = "wedding:previous"
CANDIDATE = "wedding:candidate"


def run(*args, **kwargs):
    return subprocess.check_output(args, timeout=100, **kwargs).decode().strip()


def metadata(path):
    with urlopen(Request(API + path, headers={"Accept": "application/vnd.github+json"}), timeout=20) as response:
        return json.load(response)


def select_run(runs):
    for item in runs:
        if (item["event"] not in ("push", "workflow_dispatch") or item["head_branch"] != "main"
                or item["repository"]["id"] != REPO_ID
                or (item.get("head_repository") or {}).get("id") != REPO_ID
                or item["path"] != ".github/workflows/ci.yml"):
            continue
        if item["status"] != "completed" or item["conclusion"] != "success":
            return None
        sha = item["head_sha"]
        if not re.fullmatch("[0-9a-f]{40}", sha):
            raise ValueError("Invalid commit")
        return sha, f"wedding-{int(item['id'])}-{int(item['run_attempt'])}"
    return None


def main_head():
    return run("git", "ls-remote", "--exit-code", f"https://github.com/{REPO}.git", "refs/heads/main").split()[0]


def fetch(tag, sha, dest):
    release = metadata("/releases/tags/" + tag)
    if release["target_commitish"] != sha or release["tag_name"] != tag or release["draft"]:
        raise ValueError("Release does not match the workflow run")
    asset, = [a for a in release["assets"] if a["name"] == ARCHIVE]
    if not 0 < asset["size"] <= LIMIT:
        raise ValueError("Unexpected release size")
    url = f"https://github.com/{REPO}/releases/download/{tag}/{ARCHIVE}"
    with urlopen(url, timeout=40) as response:
        data = response.read(LIMIT + 1)
    if len(data) != asset["size"] or asset["digest"] != "sha256:" + hashlib.sha256(data).hexdigest():
        raise ValueError("Release checksum mismatch")
    dest.write_bytes(data)


def rootfs(archive, dest):
    # Repack only regular application files, never extract GitHub archives onto the host.
    seen = set()
    total = 0
    with tarfile.open(archive, "r:gz") as src, tarfile.open(dest, "w") as out:
        for entry in src:
            if entry.isdir():
                continue
            name = entry.name
            total += entry.size
            if (not entry.isfile() or name in seen or len(seen) >= 1024 or total > LIMIT
                    or entry.size < 0 or len(name) > 240
                    or not re.fullmatch(r"wedding|dist/(?:[A-Za-z0-9_-][A-Za-z0-9_.-]*/)*[A-Za-z0-9_-][A-Za-z0-9_.-]*", name)):
                raise ValueError("Unexpected archive member")
            seen.add(name)
            item = tarfile.TarInfo("app/" + name)
            item.mode = 0o555 if name == "wedding" else 0o444
            item.size = entry.size
            with src.extractfile(entry) as stream:
                out.addfile(item, stream)
    if not {"wedding", "dist/index.html"} <= seen:
        raise ValueError("Incomplete release")


def snapshot():
    with sqlite3.connect(f"file:{DATABASE}?mode=ro", uri=True) as db:
        with sqlite3.connect(STATE / "pending.db") as backup:
            db.backup(backup)
            if backup.execute("PRAGMA integrity_check").fetchone() != ("ok",):
                raise ValueError("Database backup failed")
    os.replace(STATE / "pending.db", STATE / "before-deploy.db")


def check(port, live=False):
    for _ in range(100 if live else 12):
        try:
            base = f"http://127.0.0.1:{port}"
            with urlopen(base + "/", timeout=3) as response:
                if b'id="root"' not in response.read(65536):
                    raise ValueError("Missing React root")
            with urlopen(base + "/api/telegram", timeout=3) as response:
                if not live or json.load(response)["username"] == "WedEugNastBot":
                    return
        except (URLError, TimeoutError, ConnectionError):
            pass
        time.sleep(1)
    raise RuntimeError("Wedding readiness check failed")


def stage(archive, sha):
    image = archive.with_suffix(".tar")
    rootfs(archive, image)
    run("docker", "import", "-c", "USER 18427:18427", "-c", "WORKDIR /app",
        "-c", 'ENTRYPOINT ["/app/wedding"]', "-c", "LABEL org.opencontainers.image.revision=" + sha,
        str(image), CANDIDATE)
    cid = run("docker", "run", "--rm", "-d", "--read-only", "--cap-drop=ALL",
              "--security-opt=no-new-privileges", "--pids-limit=96", "--memory=192m",
              "--tmpfs", "/app/.data:uid=18427,gid=18427,mode=0700",
              "-p", "127.0.0.1::8080", "-e", "LISTEN_ADDR=0.0.0.0:8080", CANDIDATE)
    try:
        port = int(run("docker", "port", cid, "8080/tcp").split(":")[-1])
        check(port)
    finally:
        subprocess.run(["docker", "rm", "-f", cid], timeout=20, check=False)


def activate(image):
    run("docker", "tag", image, CURRENT)
    run("docker", "compose", "up", "-d", "--no-build", "--pull", "never",
        "--force-recreate", "wedding", "proxy")
    check(18427, live=True)


def rollout(tag):
    snapshot()
    old = run("docker", "image", "inspect", PREVIOUS, "-f", "{{.Id}}") if (STATE / "active").exists() else None
    run("docker", "tag", CURRENT, PREVIOUS)
    try:
        activate(CANDIDATE)
    except Exception:
        (STATE / "failed").write_text(tag)
        print("Restoring previous image", flush=True)
        activate(PREVIOUS)
        raise
    (STATE / "active").write_text(tag)
    if old:
        # Docker refuses to remove an image used by a container or another tag.
        subprocess.run(["docker", "image", "rm", old], check=False, timeout=30)
    print("Deployed", tag)


def main():
    try:
        runs = metadata("/actions/workflows/ci.yml/runs?branch=main&per_page=25")
    except HTTPError as exc:
        if exc.code == 404:
            print("Waiting for ci.yml on GitHub")
            return
        raise
    ready = select_run(runs["workflow_runs"])
    if not ready:
        return
    sha, tag = ready
    for status in ("active", "failed"):
        marker = STATE / status
        if marker.exists() and marker.read_text() == tag:
            return
    if main_head() != sha:
        return
    if shutil.disk_usage(STATE).free < 320 * 1024 * 1024 + DATABASE.stat().st_size:
        raise RuntimeError("Not enough disk space for deployment")
    with tempfile.TemporaryDirectory(dir=STATE) as folder:
        archive = Path(folder) / ARCHIVE
        fetch(tag, sha, archive)
        try:
            stage(archive, sha)
            if main_head() == sha:
                rollout(tag)
        finally:
            subprocess.run(["docker", "image", "rm", CANDIDATE], check=False, timeout=30)


if __name__ == "__main__":
    main()
