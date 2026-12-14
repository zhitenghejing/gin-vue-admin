#!/usr/bin/env python3
"""Explicit LAN gateway and public tunnel for an owned preview."""
import argparse
import contextlib
import hashlib
from html.parser import HTMLParser
import ipaddress
import json
from pathlib import Path
import re
import shutil
import socket
import socketserver
import subprocess
import sys
import threading
import time
from urllib.parse import urlsplit
import urllib.error
import urllib.request
import uuid

import preview


def config(home):
    file = home / 'network.json'
    return json.loads(file.read_text()) if file.exists() else None


def units(home):
    key = hashlib.sha256(str(home).encode()).hexdigest()[:16]
    return 'gva-lan-' + key, 'gva-public-' + key


def active(unit):
    return subprocess.run(['systemctl', '--user', 'is-active', '--quiet', unit]).returncode == 0


def ensure_identity_relay(home):
    """Optional per-preview egress for intermittent TLS failures on the dev host."""
    settings = config(home) or {}
    if settings.get('identityRelay') is not True:
        return
    import preview_identity
    profile = json.loads((home / 'identity.json').read_text())
    issuer = urlsplit(preview_identity.read_config(home / 'config.yaml')['identity']['issuer'])
    proxy = settings.get('httpsProxy') or ''
    address = re.fullmatch(r'http://127\.0\.0\.1:([1-9][0-9]{3,4})', proxy)
    hostname = settings.get('hostname') or ''
    if (not address or not 1024 <= int(address[1]) <= 65535 or int(address[1]) == settings.get('port')
            or profile.get('httpsProxy') != proxy or profile.get('origin') != 'https://' + hostname
            or issuer.scheme != 'https' or issuer.netloc != issuer.hostname or not issuer.hostname
            or any(not re.fullmatch(r'(?:[a-z0-9][a-z0-9-]*\.)+[a-z][a-z0-9-]*', h)
                   for h in (issuer.hostname, hostname))):
        raise RuntimeError('expected an owned loopback relay and two explicit HTTPS hostnames')
    port = int(address[1])
    folder = home / 'network/identity-egress'
    folder.mkdir(exist_ok=True, parents=True, mode=0o700)
    path = folder / 'egress.json'
    expected = {'port': port, 'retryHello': True, 'hosts': sorted({hostname, issuer.hostname})}
    unit = units(home)[0] + '-egress'
    if active(unit):
        if not path.is_file() or json.loads(path.read_text()) != expected:
            raise RuntimeError('stop this preview before changing the active identity relay')
    else:
        # Do not treat an unrelated listener as a successful readiness probe.
        try:
            with socket.socket() as check:
                check.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                check.bind(('127.0.0.1', port))
                check.listen()
        except OSError as error:
            raise RuntimeError('identity relay port is already in use') from error
        preview.private_json(path, expected)
        subprocess.run(['systemd-run', '--user', '--collect', '--property=Restart=on-failure', '--property=RestartSec=2',
                        '--unit=' + unit, sys.executable, '-B', str(preview.ROOT / 'scripts/preview_egress.py'),
                        'serve', '--home', str(folder)], check=True, stdout=sys.stderr)
    deadline = time.monotonic() + 5
    while True:
        try:
            with socket.create_connection(('127.0.0.1', port), timeout=1):
                return
        except OSError:
            if time.monotonic() >= deadline:
                raise RuntimeError('identity relay did not start')
            time.sleep(0.1)


def stop(home, *, keep_relay=False):
    if not config(home):
        return
    owned = list(reversed(units(home)))
    if not keep_relay and (home / 'network/identity-egress/egress.json').is_file():
        owned.append(units(home)[0] + '-egress')
    for unit in owned:
        result = subprocess.run(['systemctl', '--user', 'show', unit, '-p', 'LoadState', '--value'], capture_output=True, text=True)
        if result.stdout.strip() not in ('', 'not-found'):
            subprocess.run(['systemctl', '--user', 'stop', unit], check=True, stdout=subprocess.DEVNULL)


def public_url(home):
    settings = config(home)
    if settings and settings.get('lanOnly'):
        return None
    if settings and settings.get('hostname'):
        return 'https://' + settings['hostname']
    file = home / 'network/tunnel.log'
    urls = re.findall(r'https://[a-z0-9-]+\.trycloudflare\.com', file.read_text(errors='replace')) if file.exists() else []
    return urls[-1] if urls else None


def automatic_gateway(home, settings):
    identity = home / 'identity.json'
    profile = json.loads(identity.read_text()) if identity.exists() else {}
    location = profile.get('siteControlAutomationConfig')
    if not location:
        return None
    path = Path(location)
    if not path.is_absolute() or not path.is_file() or path.stat().st_mode & 0o077:
        raise RuntimeError('site automation requires a private configuration file')
    cfg = json.loads(path.read_text())
    domain = cfg.get('publicDomain', '')
    listen = cfg.get('gatewayListen', '')
    match = re.fullmatch(r'127\.0\.0\.1:([1-9][0-9]{3,4})', listen)
    machine = profile.get('siteControlMachineTLS', {}).get('bind')
    labels = domain.split('.')
    if (not match or not 1024 <= int(match[1]) <= 65535 or listen == machine
            or int(match[1]) == settings.get('port') or len(labels) < 2 or len(domain) > 216
            or labels[-1].isdigit()
            or any(not re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', label) for label in labels)):
        raise RuntimeError('invalid automatic gateway domain or loopback address')
    return cfg


def check_automatic_gateway(home):
    settings = config(home) or {}
    cfg = automatic_gateway(home, settings)
    if not cfg:
        return
    # A probe for an unallocated hostname must never fall back to the console.
    req = urllib.request.Request('http://' + cfg['gatewayListen'] + '/',
                                 headers={'Host': 'unregistered.' + cfg['publicDomain']})
    try:
        response = preview.HTTP.open(req, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        if response.status != 404 or response.headers.get('Cache-Control') != 'no-store':
            raise RuntimeError('automatic gateway did not reject unregistered site')
    if cfg.get('vpnSocket'):
        run = Path(cfg['vpnSocket']).parent
        for name in ('vpn.sock', 'control.sock', 'issuer.sock'):
            socket_path = run / name
            if socket_path.is_symlink() or not socket_path.is_socket() or socket_path.stat().st_mode & 0o077:
                raise RuntimeError('automatic gateway needs private VPN bridge sockets')
        # Only vpn.sock belongs to the independent sidecar. The other
        # listeners are created by GVA before the gateway starts serving.
        # Empty connections to control.sock would produce TLS error logs.
        with socket.socket(socket.AF_UNIX) as client:
            client.settimeout(2)
            client.connect(str(run / 'vpn.sock'))


def tunnel_ingress(home, settings):
    routes = [{'hostname': settings['hostname'], 'service': f'http://127.0.0.1:{settings["port"]}'}]
    gateway = automatic_gateway(home, settings)
    if gateway:
        # Only traffic already routed to this named tunnel is affected. The
        # gateway requires a paired exact Host and returns 404 for every other one.
        routes.append({'hostname': '*.' + gateway['publicDomain'], 'service': 'http://' + gateway['gatewayListen']})
    return routes + [{'service': 'http_status:404'}]


def start(home, root, refresh=False):
    settings = config(home)
    if not settings:
        return
    check_automatic_gateway(home)
    gateway, tunnel = units(home)
    if refresh:
        stop(home, keep_relay=True)
    common = ['systemd-run', '--user', '--collect', '--property=Restart=on-failure', '--property=RestartSec=2']
    if not active(gateway):
        subprocess.run(common + ['--unit=' + gateway, sys.executable, '-B', str(root / 'scripts/preview_network.py'),
                                'gateway', '--state', str(preview.STATE)], check=True, stdout=sys.stderr)
    record = preview.load()
    deadline = time.monotonic() + 15
    while True:
        try:
            probe(f'http://127.0.0.1:{settings["port"]}', record)
            break
        except (OSError, RuntimeError):
            if time.monotonic() >= deadline:
                raise RuntimeError('LAN gateway did not serve the owned preview; public tunnel not started')
            time.sleep(0.2)
    if settings.get('lanOnly'):
        check(home, record)
        return
    old_url = public_url(home)
    started = not active(tunnel)
    if started:
        cloudflared = shutil.which('cloudflared')
        if not cloudflared:
            raise RuntimeError('cloudflared is not installed')
        if settings.get('tunnelId'):
            tunnel_config = home / 'network/cloudflared.yml'
            preview.private_json(tunnel_config, {
                'tunnel': settings['tunnelId'],
                'credentials-file': str(home / 'network/credentials.json'),
                'ingress': tunnel_ingress(home, settings),
            })
            command = [cloudflared, 'tunnel', '--config', str(tunnel_config), '--no-autoupdate',
                       '--protocol', 'http2', '--logfile', str(home / 'network/tunnel.log'), 'run', settings['tunnelId']]
        else:
            command = [cloudflared, 'tunnel', '--config', '/dev/null', '--no-autoupdate', '--protocol', 'http2',
                       '--url', f'http://127.0.0.1:{settings["port"]}', '--logfile', str(home / 'network/tunnel.log')]
        subprocess.run(common + ['--unit=' + tunnel] + command, check=True, stdout=sys.stderr)
    deadline = time.monotonic() + 45
    changed_quick_url = started and not settings.get('tunnelId')
    while (not public_url(home) or (changed_quick_url and public_url(home) == old_url)) and time.monotonic() < deadline:
        time.sleep(0.2)
    if not public_url(home) or (changed_quick_url and public_url(home) == old_url):
        raise RuntimeError('public tunnel has no URL yet; inspect network/tunnel.log')
    deadline = time.monotonic() + 45
    while True:
        try:
            check(home, record)
            break
        except (OSError, RuntimeError):
            if time.monotonic() >= deadline:
                raise
            time.sleep(0.5)


def status(home):
    settings = config(home)
    if not settings:
        return {}
    gateway, tunnel = units(home)
    lan_only = settings.get('lanOnly')
    return {'lanUrl': f'http://{settings["host"]}:{settings["port"]}', 'publicUrl': public_url(home),
            'publicMode': 'disabled' if lan_only else 'named' if settings.get('tunnelId') else 'temporary',
            'lanService': 'running' if active(gateway) else 'stopped',
            'publicService': 'disabled' if lan_only else 'running' if active(tunnel) else 'stopped'}


def probe(url, record, https_proxy=None):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({'https': https_proxy} if https_proxy else {}))
    def fetch(address, require_build=False):
        request = urllib.request.Request(address, headers={'User-Agent': 'GVA-Preview-Probe/1.0'})
        with opener.open(request, timeout=15) as response:
            if response.status != 200 or (require_build and response.headers.get('X-GVA-Preview-Build') != record['buildId']):
                raise RuntimeError('network endpoint serves a different preview')
            return response.read()
    body = fetch(url.rstrip('/') + '/', require_build=True)
    digest = hashlib.sha256(body).hexdigest()
    verified = 0
    if digest != record['indexSha256']:
        # An edge may inject analytics into HTML. Verify the owned origin and
        # every local entry asset instead of accepting only the build header.
        original = fetch(record['url'].rstrip('/') + '/', require_build=True)
        if hashlib.sha256(original).hexdigest() != record['indexSha256']:
            raise RuntimeError('network endpoint serves a different preview')
        class Assets(HTMLParser):
            def __init__(self, html):
                super().__init__()
                self.paths = set()
                self.feed(html.decode('utf-8'))
            def handle_starttag(self, tag, attrs):
                if tag in ('script', 'link'):
                    for name, value in attrs:
                        if name in ('src', 'href') and value and re.fullmatch(r'/assets/[^/?#]+\.(?:js|css)', value):
                            self.paths.add(value)
        expected = Assets(original).paths
        if not expected or Assets(body).paths != expected:
            raise RuntimeError('network endpoint frontend asset references differ from the preview')
        for path in sorted(expected):
            source = fetch(record['url'].rstrip('/') + path)
            delivered = fetch(url.rstrip('/') + path)
            if not source or hashlib.sha256(source).digest() != hashlib.sha256(delivered).digest():
                raise RuntimeError('network endpoint frontend asset differs from the preview: ' + path)
            verified += 1
    return {'indexSha256': digest, 'indexBytes': len(body), 'assetsVerified': verified}


def check(home, record):
    endpoints = status(home)
    if endpoints.get('lanService') != 'running':
        raise RuntimeError('configured preview network services are not running')
    lan = probe(endpoints['lanUrl'], record)
    if endpoints['publicMode'] == 'disabled':
        return {'lanProbe': 'passed', 'networkIntegrity': {'lan': lan}}
    if endpoints.get('publicService') != 'running' or not endpoints.get('publicUrl'):
        raise RuntimeError('configured preview public tunnel is not running')
    public = probe(endpoints['publicUrl'], record, config(home).get('httpsProxy'))
    return {'lanProbe': 'passed', 'publicProbe': 'passed', 'networkIntegrity': {'lan': lan, 'public': public}}


class Forwarder(socketserver.BaseRequestHandler):
    def handle(self):
        try:
            record = preview.load()
            if not record or not preview.owns_process(record):
                self.request.sendall(b'HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n')
                return
            target = urlsplit(record['url'])
            with socket.create_connection(('127.0.0.1', target.port), timeout=5) as backend:
                backend.settimeout(None)
                def pump(source, destination):
                    try:
                        while True:
                            data = source.recv(65536)
                            if not data:
                                break
                            destination.sendall(data)
                    except OSError:
                        pass
                    finally:
                        with contextlib.suppress(OSError):
                            destination.shutdown(socket.SHUT_WR)
                thread = threading.Thread(target=pump, args=(self.request, backend), daemon=True)
                thread.start()
                pump(backend, self.request)
        except (OSError, ValueError, RuntimeError):
            return


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


def gateway(home):
    settings = config(home)
    with Server(('127.0.0.1', settings['port']), Forwarder) as local, Server((settings['host'], settings['port']), Forwarder) as lan:
        threading.Thread(target=local.serve_forever, daemon=True).start()
        lan.serve_forever()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['configure', 'gateway', 'status', 'stop'])
    parser.add_argument('--state')
    parser.add_argument('--host')
    parser.add_argument('--port', type=int)
    parser.add_argument('--hostname')
    parser.add_argument('--tunnel-id')
    parser.add_argument('--credentials')
    parser.add_argument('--lan-only', action='store_true', help='Open only the LAN gateway, without a public tunnel')
    args = parser.parse_args()
    if args.state:
        preview.STATE = Path(args.state).resolve()
    home = preview.directory()
    if args.action == 'gateway':
        gateway(home)
        return
    with preview.locked():
        if args.action == 'configure':
            address = ipaddress.ip_address(args.host)
            ranges = [ipaddress.ip_network(n) for n in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')]
            if not any(address in r for r in ranges) or not 1024 <= args.port <= 65535:
                raise RuntimeError('an explicit RFC1918 address and unprivileged port are required')
            if not preview.load():
                raise RuntimeError('start the owned preview first')
            settings = {**(config(home) or {}), 'host': args.host, 'port': args.port}
            credentials = None
            if args.lan_only:
                if any((args.hostname, args.tunnel_id, args.credentials)):
                    raise RuntimeError('LAN-only preview cannot also configure a named public tunnel')
                if settings.get('tunnelId'):
                    raise RuntimeError('a named public preview cannot be converted to LAN-only')
                settings['lanOnly'] = True
            if any((args.hostname, args.tunnel_id, args.credentials)):
                if not all((args.hostname, args.tunnel_id, args.credentials)):
                    raise RuntimeError('named tunnels require --hostname, --tunnel-id and --credentials together')
                hostname = args.hostname.lower()
                if not re.fullmatch(r'(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9-]{2,63}', hostname):
                    raise RuntimeError('invalid public hostname')
                tunnel_id = str(uuid.UUID(args.tunnel_id))
                credentials = json.loads(Path(args.credentials).read_text())
                if str(uuid.UUID(credentials.get('TunnelID', ''))) != tunnel_id:
                    raise RuntimeError('tunnel credentials do not match the requested tunnel')
                identity_file = home / 'identity.json'
                if settings.get('lanOnly') and identity_file.exists():
                    raise RuntimeError('reconfigure the LAN login origin before enabling a public tunnel')
                settings.pop('lanOnly', None)
                settings.update(hostname=hostname, tunnelId=tunnel_id)
            if config(home):
                stop(home)
            # Validate both binds before saving the network configuration.
            with Server(('127.0.0.1', args.port), Forwarder), Server((args.host, args.port), Forwarder):
                pass
            (home / 'network').mkdir(exist_ok=True, mode=0o700)
            if credentials is not None:
                preview.private_json(home / 'network/credentials.json', credentials)
            preview.private_json(home / 'network.json', settings)
            start(home, preview.ROOT)
        elif args.action == 'stop':
            stop(home)
        print(json.dumps(status(home), indent=2))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print(f'Preview network failed: {error}', file=sys.stderr)
        sys.exit(1)
