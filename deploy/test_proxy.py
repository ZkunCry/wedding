import base64
from email.message import Message
from io import BytesIO, StringIO
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError
from urllib.parse import quote

proxy = runpy.run_path(str(Path(__file__).with_name('proxy-config.py')))


class ProxyTests(unittest.TestCase):
    @patch('builtins.print')
    def test_ipv4_activation_and_rollback(self, output):
        recover = proxy['recover']
        profile = {'outbounds': [{'protocol': 'vless'}]}
        lock = Mock(LOCK_EX=2, LOCK_NB=4)
        for candidate_ok, live_ok, restarts in [(True, True, 1), (True, False, 2), (False, False, 0)]:
            with tempfile.TemporaryDirectory() as root:
                target = Path(root) / 'proxy.json'
                target.write_text('prior')
                restart = Mock()

                def probe(path):
                    self.assertEqual(json.loads(path.read_text())['outbounds'][0]['targetStrategy'], 'ForceIPv4')
                    if os.name == 'nt':
                        # Windows cannot replace or unlink a read-only test file.
                        path.chmod(0o600)
                    return candidate_ok

                overrides = dict(PROXY_FILE=target, open=lambda *args: StringIO(),
                                 device_id=lambda p: 'registered', subscription=Mock(return_value='none'),
                                 candidates=lambda _: [('Test', profile)], probe=probe, restart=restart,
                                 check_proxy=Mock(side_effect=[False, live_ok]))
                with patch.dict(sys.modules, fcntl=lock), patch('os.chdir'), patch('os.chown', create=True), \
                        patch.dict(recover.__globals__, overrides):
                    url = 'https://manage.shukalife.site/test'
                    if live_ok:
                        recover(url, ipv4=True)
                    else:
                        with self.assertRaises(RuntimeError):
                            recover(url, ipv4=True)
                self.assertEqual(target.read_text() == 'prior', not live_ok)
                self.assertEqual(restart.call_count, restarts)
                target.chmod(0o600)

    def test_ipv4_preserves_tunnel(self):
        base = {'inbounds': [{'listen': '127.0.0.1'}],
                'outbounds': [{'protocol': 'vless', 'settings': {'id': 'example'}}]}
        result = proxy['ipv4_profile'](base)
        self.assertNotIn('targetStrategy', base['outbounds'][0])
        self.assertEqual(result['inbounds'], base['inbounds'])
        self.assertEqual(result['outbounds'], [{**base['outbounds'][0], 'targetStrategy': 'ForceIPv4'}])
        self.assertEqual(result['dns'], {'servers': ['localhost'], 'queryStrategy': 'UseIPv4'})

    def test_curl_phase(self):
        stage = proxy['curl_stage']
        self.assertEqual(stage('000 0.000100 0.015'), 'TLS established')
        self.assertIn('TLS incomplete', stage('000 0.000100 0.000000'))
        self.assertIn('not connected', stage('000 0 0'))
        self.assertEqual(stage(None), 'phase unknown')

    def test_log_summary_does_not_expose_input(self):
        line = 'REALITY: processed invalid connection from hidden.example to tcp:127.0.0.1:123, token=hidden'
        self.assertEqual(proxy['log_summary'](line), 'REALITY verification failed')
        self.assertEqual(proxy['log_summary']('secret@hidden.example:443'), 'no known markers')
        self.assertEqual(proxy['log_summary']('dial tcp example.com: i/o timeout'), 'timeout')

    def test_diagnostics_use_registered_profiles_without_switching(self):
        diagnose = proxy['diagnose']
        probe, fetch, restart = Mock(), Mock(), Mock()
        profiles = [('Германия', 1), ('Франция', 2), ('Россия', 3)]
        with patch.dict(diagnose.__globals__, device_id=lambda p: 'registered', subscription=fetch,
                        candidates=lambda data: profiles, diagnose_profile=probe, restart=restart), patch('builtins.print'):
            diagnose('https://manage.shukalife.site/s/test')
        fetch.assert_called_once_with('https://manage.shukalife.site/s/test')
        self.assertEqual([call.args[0] for call in probe.call_args_list], [1, 3])
        restart.assert_not_called()

    def test_device_registration(self):
        fetch = proxy['subscription']
        url = 'https://manage.shukalife.site/s/test-private'
        raw = 'vless://11111111-2222-3333-4444-555555555555@example.org:443#' + quote('🇩🇪 Германия')
        def respond(*args, **kwargs):
            res = BytesIO(raw.encode())
            res.status = 200
            res.headers = Message()
            res.headers['X-Hwid-Active'] = 'true'
            return res

        opener = Mock()
        opener.open.side_effect = respond
        with tempfile.TemporaryDirectory() as tmp, patch('sys.stderr', new_callable=StringIO) as log:
            path = Path(tmp) / 'id'
            with patch.dict(fetch.__globals__, DEVICE_FILE=path, build_opener=lambda *args: opener):
                with self.assertRaises(RuntimeError):
                    fetch('https://other.example/s/test', True)
                self.assertFalse(path.exists())
                self.assertEqual(fetch(url, True), raw)
                device = path.read_text().strip()
                if os.name == 'posix':
                    self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                self.assertEqual(fetch(url, True), raw)
                self.assertEqual(fetch(url), raw)
                for call in opener.open.call_args_list:
                    req = call.args[0]
                    self.assertEqual(req.get_header('X-hwid'), device)
                    self.assertEqual(req.get_header('X-device-model'), 'Wedding VPS')
                    self.assertEqual(req.get_header('X-device-os'), 'Linux')
                self.assertNotIn(device, log.getvalue())
                self.assertNotIn(url, log.getvalue())
                self.assertNotIn(raw, log.getvalue())
                for header, reason in [('X-Hwid-Max-Devices-Reached', 'limit reached'),
                                       ('X-Hwid-Not-Supported', 'did not accept')]:
                    headers = Message()
                    headers[header] = 'true'
                    opener.open.side_effect = HTTPError(url, 404, 'test', headers, BytesIO())
                    with self.assertRaisesRegex(RuntimeError, reason):
                        fetch(url, True)
                    self.assertEqual(path.read_text().strip(), device)
                path.write_text('broken')
                with self.assertRaisesRegex(RuntimeError, 'Invalid saved'):
                    fetch(url, True)
                self.assertEqual(path.read_text(), 'broken')

    def test_only_standard_nodes(self):
        titles = ['🇩🇪 Германия', '🇫🇷 Франция 🔥', '🇫🇷 Франция 🔥', '🇩🇪 Германия (Белые списки)',
                  '🇩🇪 Белые', '🇩🇪 Whitelist', '🇩🇪 WL', '🇩🇪 Обход', '🇩🇪 Германия | БС']
        uri = 'vless://11111111-2222-3333-4444-555555555555@example.org:443?security=reality&type=tcp&sni=example.org&pbk=test#'
        raw = '\n'.join(uri.replace('example.org', f'node{titles.index(t)}.example.org') + quote(t) for t in titles)
        for data in [raw, base64.b64encode(raw.encode()).decode()]:
            nodes = list(proxy['candidates'](data))
            self.assertEqual([name for name, _ in nodes], ['Германия', 'Франция'])
            self.assertEqual(proxy['select'](data, 'Германия'), nodes[0][1])
            self.assertEqual(nodes[0][1]['inbounds'][0]['listen'], '127.0.0.1')

    @patch('builtins.print')
    def test_proxy_health(self, output):
        for result, healthy in [('302 0.1 0.2', True), ('502 0.1 0.4', False), (subprocess.CalledProcessError(28, ['curl']), False)]:
            with patch.object(subprocess, 'check_output', side_effect=['42', result]):
                self.assertEqual(proxy['check_proxy']('test'), healthy)
