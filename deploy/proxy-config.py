"""Convert one standard subscription profile from stdin into Xray JSON on stdout."""
import base64
import json
import re
import sys
import uuid
from urllib.parse import parse_qsl, unquote, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def select(raw, country):
    if '://' not in raw:
        raw = base64.urlsafe_b64decode(raw + '===').decode()
    for line in raw.splitlines():
        if not line.startswith('vless://'):
            continue
        node = urlsplit(line)
        title = unquote(node.fragment).strip()
        if not re.fullmatch(r'[🇦-🇿]{2}\s+' + re.escape(country) + r'(?:\s+🔥)?', title):
            continue
        params = dict(parse_qsl(node.query))
        if params.get('security') != 'reality' or params.get('type') != 'tcp':
            continue
        if not (node.hostname and node.port and params.get('sni') and params.get('pbk')):
            continue
        user = {'id': str(uuid.UUID(node.username)), 'encryption': 'none'}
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


if __name__ == '__main__':
    try:
        url = sys.stdin.readline().strip()
        if urlsplit(url).scheme != 'https':
            raise ValueError()
        req = Request(url, headers={'User-Agent':'v2rayNG/1.10.11'})
        with build_opener(NoRedirect).open(req, timeout=15) as response:
            data = response.read(4000000).decode().strip()
        config = select(data, sys.argv[1])
    except Exception as exc:
        sys.exit("Cannot load selected profile: " + type(exc).__name__)
    json.dump(config,sys.stdout)
