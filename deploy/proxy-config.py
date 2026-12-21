"""Convert one standard subscription profile from stdin into Xray JSON on stdout."""
import base64
from email.utils import parsedate_to_datetime
import getpass
import json
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import tempfile
import time
import uuid
from urllib.error import HTTPError
from urllib.parse import parse_qsl, unquote, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

DEVICE_FILE = Path('/etc/wedding/proxy-device-id')
PROXY_FILE = Path('/etc/wedding/proxy.json')


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def standard_nodes(raw):
    if '://' not in raw:
        raw = base64.urlsafe_b64decode(raw + '===').decode()
    for line in raw.splitlines():
        if not line.startswith('vless://'):
            continue
        node = urlsplit(line)
        title = unquote(node.fragment).strip()
        match = re.fullmatch(r'[🇦-🇿]{2}\s+([А-Яа-яЁёA-Za-z-]{2,32})(?:\s+🔥)?', title)
        if not match or re.search('бел|списк|white|лист|bypass|бс|wl|обход', title, re.I):
            continue
        yield match[1], node


def select(raw, country):
    for name, node in standard_nodes(raw):
        if name != country:
            continue
        params = dict(parse_qsl(node.query))
        if params.get('security') != 'reality' or params.get('type') != 'tcp':
            continue
        if not (node.hostname and node.port and params.get('sni') and params.get('pbk')):
            continue
        user = {'id': str(uuid.UUID(node.username)), 'encryption': params.get('encryption') or 'none'}
        if params.get('flow'):
            user['flow'] = params['flow']
        reality = {'serverName': params['sni'], 'fingerprint': params.get('fp','chrome'),
                   'publicKey': params['pbk'], 'shortId': params.get('sid',''),
                   'spiderX': params.get('spx','/')}
        return {
            'log': {'loglevel':'none'},
            'inbounds': [{'listen':'127.0.0.1','port':1080,'protocol':'socks',
                          'settings':{'auth':'noauth','udp':False}}],
            'outbounds': [{'protocol':'vless',
                           'settings':{'vnext':[{'address':node.hostname,'port':node.port,'users':[user]}]},
                           'streamSettings':{'network':'tcp','security':'reality','realitySettings':reality}}]
        }
    raise ValueError('No matching standard node')


def candidates(raw):
    seen = set()
    for country, node in standard_nodes(raw):
        try:
            config = select(node.geturl(), country)
        except ValueError:
            print(country, 'unsupported profile')
            continue
        key = json.dumps(config, sort_keys=True)
        if key not in seen:
            seen.add(key)
            yield country, config


def device_id(path, register=False):
    # One private installation ID for this VPS, independent of container rebuilds.
    if register:
        try:
            fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        except FileExistsError:
            pass
        else:
            with os.fdopen(fd, 'w', encoding='ascii') as out:
                out.write(str(uuid.uuid4()) + '\n')
                out.flush()
                os.fsync(out.fileno())
    try:
        value = path.read_text(encoding='ascii').strip()
    except FileNotFoundError:
        return None
    if not re.fullmatch(r'[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}', value):
        raise RuntimeError('Invalid saved installation ID. Restore the original device file.')
    return value


def report_device_status(status, headers):
    def enabled(key):
        return headers.get(key, '').strip().lower() in ('true', '1')

    print('Subscription HTTP', status, file=sys.stderr)
    if headers.get('Date'):
        try:
            skew = abs(time.time() - parsedate_to_datetime(headers['Date']).timestamp())
            print('Time difference from subscription server (seconds):', round(skew), file=sys.stderr)
        except (ValueError, TypeError, OverflowError):
            pass
    if enabled('x-hwid-max-devices-reached') or enabled('x-hwid-limit'):
        raise RuntimeError('Device limit reached. Existing devices unchanged.')
    if enabled('x-hwid-not-supported'):
        raise RuntimeError('Provider did not accept the device identifier.')
    if enabled('x-hwid-active'):
        print('Provider reports HWID enabled.', file=sys.stderr)
    else:
        print('Provider did not report HWID status.', file=sys.stderr)
    if not 200 <= status < 300:
        raise RuntimeError('Subscription request rejected. Existing proxy unchanged.')
    print('Check the device list for Wedding VPS (Linux).', file=sys.stderr)


def subscription(url, register=False):
    parsed = urlsplit(url)
    if parsed.scheme != 'https' or not parsed.hostname or parsed.username or parsed.password:
        raise ValueError()
    provider = parsed.hostname == 'manage.shukalife.site' and parsed.port in (None, 443)
    if register and not provider:
        raise RuntimeError('Use the original Shuka subscription URL.')
    hwid = device_id(DEVICE_FILE, register) if provider else None
    headers = {'User-Agent': 'v2rayNG/1.10.11'}
    if hwid:
        headers = {'User-Agent': 'WeddingProxy/1.0 (Linux; Xray)', 'X-HWID': hwid,
                   'X-Device-OS': 'Linux', 'X-Device-Model': 'Wedding VPS',
                   'Accept': 'text/plain, application/octet-stream'}
    req = Request(url, headers=headers)
    try:
        response = build_opener(NoRedirect).open(req, timeout=15)
    except HTTPError as exc:
        with exc:
            report_device_status(exc.code, exc.headers)
        raise
    with response:
        if hwid:
            report_device_status(response.status, response.headers)
            if response.headers.get_content_type() == 'text/html':
                raise RuntimeError('Received a web page instead of Xray profiles. Check provider support for Linux Xray.')
        raw = response.read(4000000).decode().strip()
    if hwid and not any(standard_nodes(raw)):
        raise RuntimeError('No standard VLESS profiles returned. Check provider support for Linux Xray.')
    return raw


def run(*args):
    return subprocess.check_output(args, timeout=45, text=True, stderr=subprocess.DEVNULL).strip()


def curl_stage(output):
    try:
        code, connected, tls = output.split()
        if float(tls) > 0:
            return 'TLS established'
        if float(connected) > 0:
            return 'local socket connected, TLS incomplete'
        return 'local socket not connected'
    except (AttributeError, ValueError):
        return 'phase unknown'


def check_proxy(container, host='api.telegram.org'):
    pid = run('docker', 'inspect', '-f', '{{.State.Pid}}', container)
    if not pid.isdigit() or int(pid) < 1:
        print('Proxy container is not running', flush=True)
        return False
    try:
        status = run('nsenter', '-t', pid, '-n', 'curl', '-q', '-sS', '--max-time', '15',
                     '--proxy', 'socks5h://127.0.0.1:1080', '--noproxy', '',
                     '-o', '/dev/null', '-w', '%{http_code} %{time_connect} %{time_appconnect}',
                     'https://' + host + '/').split()[0]
        print(host, 'via proxy HTTP', status, flush=True)
        return status in ('200', '301', '302', '307', '308')
    except subprocess.CalledProcessError as e:
        print(host, 'via proxy failed, curl code', e.returncode, curl_stage(e.output), flush=True)
        return False


def log_summary(data):
    # Never print raw Xray logs: they may contain addresses and credentials.
    markers = {
        'config error': ('failed to load config', 'failed to build', 'invalid config'),
        'DNS error': ('no such host', 'failed to lookup', 'server misbehaving', 'dns lookup failed'),
        'no route': ('network is unreachable', 'no route to host'),
        'TCP refused': ('connection refused',),
        'TCP reset': ('connection reset', 'broken pipe'),
        'timeout': ('i/o timeout', 'context deadline exceeded', 'handshake timeout'),
        'TLS error': ('tls handshake failed', 'tls: ', 'x509:'),
        'REALITY verification failed': ('processed invalid connection', 'failed to verify certificate',
                                        'reality: invalid', 'reality: failed'),
        'unexpected disconnect': ('eof', 'connection closed by peer'),
        'VLESS response error': ('failed to read response header', 'invalid response version'),
        'SOCKS request received': ('accepted tcp:', 'proxy/socks: tcp connect request'),
        'outbound connection attempted': ('dialing tcp', 'dialing to tcp'),
    }
    data = data.lower()
    return ', '.join(label for label, terms in markers.items() if any(t in data for t in terms)) or 'no known markers'


def check_network(container, node):
    pid = run('docker', 'inspect', '-f', '{{.State.Pid}}', container)
    if not pid.isdigit() or int(pid) < 1:
        print('Diagnostic container is not running')
        return False
    prefix = ['nsenter', '-t', pid, '-n']
    try:
        ip = socket.gethostbyname('example.com')
        status = run(*prefix, 'curl', '-q', '--noproxy', '*', '--max-time', '8', '-sS',
                     '--resolve', 'example.com:443:' + ip, '-o', '/dev/null', '-w', '%{http_code}',
                     'https://example.com/')
        print('Container direct HTTPS', status)
    except (OSError, subprocess.CalledProcessError):
        print('Container direct HTTPS failed')
    try:
        ip = socket.gethostbyname(node['address'])
        run(*prefix, 'python3', '-I', '-c',
            'import socket, sys; socket.create_connection((sys.argv[1],int(sys.argv[2])),6).close()',
            ip, str(node['port']))
        print('Container TCP to node (IPv4) OK', flush=True)
    except (OSError, subprocess.CalledProcessError):
        print('Container TCP to node (IPv4) failed', flush=True)
    return True


def diagnose_profile(config):
    name = 'wedding-check-' + uuid.uuid4().hex[:12]
    with tempfile.TemporaryDirectory(dir='/run') as tmp:
        path = Path(tmp) / 'probe.json'
        path.write_text(json.dumps({**config, 'log': {'loglevel': 'debug'}}))
        os.chown(path, 18428, 18428)
        path.chmod(0o400)
        cmd = ['docker', 'run', '--name', name, '--read-only', '--cap-drop=ALL',
               '--log-driver=none', '--security-opt=no-new-privileges', '--memory=96m',
               '--pids-limit=64', '--network=wedding_default', '--pull=never',
               '-v', f'{path}:/run/secrets/proxy.json:ro', 'wedding-proxy:local']
        with tempfile.TemporaryFile(dir=tmp) as log, subprocess.Popen(
                cmd, stdout=log, stderr=subprocess.STDOUT) as proc:
            try:
                time.sleep(2)
                node = config['outbounds'][0]['settings']['vnext'][0]
                if proc.poll() is None and check_network(name, node):
                    check_proxy(name, 'example.com')
                    check_proxy(name)
                else:
                    print('Temporary Xray stopped during startup')
            finally:
                subprocess.run(['docker', 'rm', '-f', name], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL, timeout=20)
                proc.wait(timeout=10)
                log.seek(0)
                data = log.read(262144)
                print('Xray:', log_summary(data.decode('utf8', errors='replace')), flush=True)


def diagnose(url):
    if urlsplit(url).hostname != 'manage.shukalife.site' or not device_id(DEVICE_FILE):
        raise RuntimeError('Registered Shuka installation required.')
    raw = subscription(url)
    profiles = list(candidates(raw))
    if not profiles:
        raise RuntimeError('No supported profiles.')
    selected = []
    for local in (False, True):
        item = next((p for p in profiles if (p[0] == 'Россия') == local), None)
        if item:
            selected.append(item)
    for country, config in selected:
        print('Diagnostic profile', country, flush=True)
        diagnose_profile(config)
    print('Diagnostics complete. Existing proxy unchanged.')


def probe(path):
    cid = run('docker', 'run', '-d', '--read-only', '--cap-drop=ALL', '--log-driver=none',
              '--security-opt=no-new-privileges', '--memory=96m', '--pids-limit=64',
              '--network=wedding_default', '--pull=never',
              '-v', f'{path}:/run/secrets/proxy.json:ro', 'wedding-proxy:local')
    try:
        time.sleep(1)
        return check_proxy(cid)
    finally:
        run('docker', 'rm', '-f', cid)


def restart():
    run('docker', 'compose', 'up', '-d', '--no-build', '--pull', 'never',
        '--force-recreate', '--no-deps', 'proxy')
    time.sleep(2)


def ipv4_profile(config):
    # Resolve the HTTPS destination inside Xray. Keep the VPN hop and TLS hostname.
    return {**config,
            'dns': {'servers': ['localhost'], 'queryStrategy': 'UseIPv4'},
            'outbounds': [{**entry, 'targetStrategy': 'ForceIPv4'} for entry in config['outbounds']]}


def recover(url, register=False, ipv4=False):
    import fcntl
    os.chdir('/opt/wedding')
    target = PROXY_FILE
    with open('/var/lib/wedding-deploy/deploy.lock', 'a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if ipv4 and (urlsplit(url).hostname != 'manage.shukalife.site' or not device_id(DEVICE_FILE)):
            raise RuntimeError('Registered Shuka installation required.')
        raw = subscription(url, register)
        if check_proxy('wedding-proxy-1'):
            print('Telegram reachable. No changes.')
            return
        with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
            path = Path(tmp) / 'candidate.json'
            backup = Path(tmp) / 'previous.json'
            os.link(target, backup)
            for country, config in candidates(raw):
                if ipv4:
                    config = ipv4_profile(config)
                print('Checking', country, 'IPv4' if ipv4 else 'default', flush=True)
                path.write_text(json.dumps(config))
                os.chown(path, 18428, 18428)
                path.chmod(0o400)
                if not probe(path):
                    path.unlink()
                    continue
                os.replace(path, target)
                try:
                    restart()
                    if not check_proxy('wedding-proxy-1'):
                        raise RuntimeError('New proxy failed its live check. Restoring previous profile.')
                except BaseException:
                    os.replace(backup, target)
                    restart()
                    raise
                print('Telegram reachable via', country)
                return
            raise RuntimeError('No working standard profile found. Existing proxy unchanged.')


if __name__ == '__main__':
    try:
        if sys.argv[1] in ('--recover', '--recover-ipv4', '--register', '--diagnose'):
            if not sys.stdin.isatty() or os.geteuid() != 0:
                sys.exit('Use sudo and an interactive terminal.')
            os.umask(0o077)
            url = getpass.getpass('Subscription URL (hidden): ').strip()
            if sys.argv[1] == '--diagnose':
                diagnose(url)
            else:
                recover(url, register=sys.argv[1] == '--register', ipv4=sys.argv[1] == '--recover-ipv4')
        else:
            json.dump(select(subscription(sys.stdin.readline().strip()), sys.argv[1]), sys.stdout)
    except BlockingIOError:
        sys.exit('Deployment in progress. Try again after it completes.')
    except RuntimeError as exc:
        sys.exit(str(exc))
    except subprocess.CalledProcessError as exc:
        sys.exit(f'{exc.cmd[0]} {exc.cmd[1]} failed with code {exc.returncode}')
    except Exception as exc:
        sys.exit("Proxy configuration failed: " + type(exc).__name__)
