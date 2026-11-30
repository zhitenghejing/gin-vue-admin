#!/usr/bin/env python3
"""Optional loopback CONNECT relay for development hosts with broken proxy DNS.

Resolve only explicitly allowed HTTPS hosts through public DoH. TLS stays between
the application/browser client and the public endpoint; no certificate bypass.
Installed code/state are independent of worktree and preview lifetimes.
"""
import argparse
import http.server
import ipaddress
import json
import os
from pathlib import Path
import select
import shutil
import socket
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request

CACHE = {}
LOCK = threading.Lock()
DOH_ORIGINS = ('https://1.1.1.1', 'https://1.0.0.1', 'https://cloudflare-dns.com')


def resolve(host):
    with LOCK:
        cached = CACHE.get(host)
        if cached and cached[0] > time.monotonic():
            return cached[1]
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    query = urllib.parse.urlencode({'name': host, 'type': 'A'})
    for origin in DOH_ORIGINS:
        url = origin + '/dns-query?' + query
        try:
            with opener.open(urllib.request.Request(url, headers={'Accept': 'application/dns-json',
                                                                'User-Agent': 'GVA-Preview-Egress/1.0'}), timeout=3) as response:
                value = json.load(response)
            break
        except (OSError, ValueError):
            continue
    else:
        raise OSError('no TLS-validated DNS resolver available')
    answers = [a for a in value.get('Answer', []) if a.get('type') == 1 and ipaddress.ip_address(a['data']).is_global]
    if value.get('Status') != 0 or not answers:
        raise OSError('no public IPv4 answer')
    addresses = [a['data'] for a in answers]
    with LOCK:
        CACHE[host] = (time.monotonic() + min(300, min(a['TTL'] for a in answers)), addresses)
    return addresses


class Relay(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # Never log request targets, credentials or tunnel contents.

    def do_CONNECT(self):
        settings = json.loads(self.server.settings.read_text())
        host, separator, port = self.path.rpartition(':')
        if separator != ':' or port != '443' or host not in settings['hosts']:
            self.send_error(403)
            return
        upstream = None
        try:
            for address in resolve(host):
                try:
                    upstream = socket.create_connection((address, 443), timeout=5)
                    break
                except OSError:
                    pass
            if upstream is None:
                raise OSError('upstream connection failed')
        except (OSError, ValueError):
            self.send_error(502)
            return
        self.send_response(200, 'Connection established')
        self.end_headers()
        self.connection.settimeout(None)
        upstream.settimeout(None)
        try:
            with upstream:
                while True:
                    ready, _, _ = select.select([self.connection, upstream], [], [], 120)
                    if not ready:
                        return
                    for source in ready:
                        data = source.recv(65536)
                        if not data:
                            return
                        (upstream if source is self.connection else self.connection).sendall(data)
        except OSError:
            return
        finally:
            self.close_connection = True


def private(path, value):
    with open(path, 'w', opener=lambda p, flags: os.open(p, flags, 0o600)) as stream:
        json.dump(value, stream, indent=2)
    os.chmod(path, 0o600)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['install', 'serve'])
    parser.add_argument('--home', type=Path, default=Path.home() / '.local/state/gva-keycloak')
    parser.add_argument('--host', action='append', default=[])
    args = parser.parse_args()
    home = args.home.resolve()
    settings_file = home / 'egress.json'
    if args.action == 'serve':
        settings = json.loads(settings_file.read_text())
        server = http.server.ThreadingHTTPServer(('127.0.0.1', settings['port']), Relay)
        server.settings = settings_file
        server.serve_forever()
        return
    if not (home / 'shared.json').exists():
        raise RuntimeError('configure the independent shared Keycloak first')
    settings = json.loads(settings_file.read_text()) if settings_file.exists() else None
    if not settings:
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            port = listener.getsockname()[1]
        settings = {'port': port, 'hosts': []}
    for host in args.host:
        url = urllib.parse.urlsplit('https://' + host)
        if url.hostname != host or url.port or url.path or url.username:
            raise RuntimeError('explicit DNS host required')
        settings['hosts'] = sorted(set(settings['hosts'] + [host]))
    private(settings_file, settings)
    destination = home / 'egress.py'
    if Path(__file__).resolve() != destination:
        shutil.copyfile(__file__, destination)
    proxy = 'http://127.0.0.1:' + str(settings['port'])
    shared_file = home / 'shared.json'
    shared = json.loads(shared_file.read_text())
    shared['httpsProxy'] = proxy
    private(shared_file, shared)
    unit = Path.home() / '.config/systemd/user/gva-shared-auth-egress.service'
    def quote(value):
        return '"' + str(value).replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%') + '"'
    unit.write_text('[Unit]\nDescription=Scoped GVA preview HTTPS egress\n[Service]\nExecStart='
                    + ' '.join(map(quote, [sys.executable, '-B', destination, 'serve', '--home', home]))
                    + '\nRestart=on-failure\nRestartSec=2\n[Install]\nWantedBy=default.target\n')
    subprocess.run(['systemctl', '--user', 'daemon-reload'], check=True)
    subprocess.run(['systemctl', '--user', 'enable', '--now', unit.name], check=True)
    print(json.dumps({'httpsProxy': proxy, 'allowedHosts': settings['hosts']}))


if __name__ == '__main__':
    main()
