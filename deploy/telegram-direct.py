"""Switch the deployed wedding bot to Telegram over direct HTTPS."""
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import time
from urllib.request import ProxyHandler, build_opener


OVERRIDE = Path('compose.override.yaml')
CONFIG = """services:
  wedding:
    environment:
      HTTPS_PROXY: ""
      NO_PROXY: "api.telegram.org,localhost,127.0.0.1"
    extra_hosts:
      - "api.telegram.org=149.154.167.220"
"""


def compose(*args):
    subprocess.run(['docker', 'compose', *args], check=True, timeout=100)


def recreate():
    compose('up', '-d', '--no-build', '--pull', 'never', '--force-recreate', 'wedding', 'proxy')


def ready():
    client = build_opener(ProxyHandler({}))
    for _ in range(50):
        try:
            with client.open('http://127.0.0.1:18427/api/telegram', timeout=2) as response:
                if json.load(response).get('username') == 'WedEugNastBot':
                    return True
        except (OSError, ValueError):
            pass
        time.sleep(1)
    return False


def switch():
    if OVERRIDE.exists() or Path('compose.override.yml').exists():
        raise SystemExit('Existing Compose override found. No changes made.')
    pid = subprocess.check_output(
        ['docker', 'inspect', '-f', '{{.State.Pid}}', 'wedding-wedding-1'], text=True).strip()
    if not pid.isdigit() or int(pid) < 1:
        raise SystemExit('Wedding container unavailable.')
    status = subprocess.check_output([
        'nsenter', '-t', pid, '-n', 'curl', '-q', '--noproxy', '*',
        '--resolve', 'api.telegram.org:443:149.154.167.220', '--max-time', '12',
        '-sS', '-o', '/dev/null', '-w', '%{http_code}', 'https://api.telegram.org/'
    ], text=True)
    if status not in ('200', '302'):
        raise SystemExit('Direct HTTPS unavailable. No changes made.')
    changed = False
    with OVERRIDE.open('x') as out:
        out.write(CONFIG)
    try:
        compose('config', '--quiet')
        changed = True
        recreate()
        if not ready():
            raise RuntimeError('Telegram getMe failed')
        compose('stop', 'proxy')
    except BaseException:
        OVERRIDE.unlink()
        if changed:
            print('Restoring previous proxy settings.', flush=True)
            recreate()
        raise
    print('Direct HTTPS active. @WedEugNastBot authorized. Xray stopped.')


if __name__ == '__main__':
    import fcntl
    if os.geteuid() != 0 or sys.argv[1:] not in ([], ['--restore']):
        sys.exit('Run with sudo, optionally with --restore.')
    os.chdir('/opt/wedding')
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    with open('/var/lib/wedding-deploy/deploy.lock', 'a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if sys.argv[1:]:
            if not OVERRIDE.is_file() or OVERRIDE.read_text() != CONFIG:
                sys.exit('No matching direct override. No changes made.')
            OVERRIDE.unlink()
            recreate()
        else:
            switch()
