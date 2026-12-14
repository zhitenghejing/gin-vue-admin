#!/usr/bin/env python3
"""Adopt the existing local Keycloak into a checkout-independent shared service.

No preview lifecycle command calls this script or removes its external volume.
The stopped source container and an offline copy are retained for recovery.
"""
import argparse
import datetime
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parent


def private(path, value):
    with open(path, 'w', opener=lambda p, f: os.open(p, f, 0o600)) as stream:
        stream.write(value)
    os.chmod(path, 0o600)


def install_themes(home):
    """Keep both client themes available when the shared container is recreated."""
    for name in ('gva-console', 'nightingale-ops'):
        shutil.copytree(ROOT / 'themes' / name, home / 'themes' / name, dirs_exist_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--home', type=Path, default=Path.home() / '.local/state/gva-keycloak')
    parser.add_argument('--hostname', required=True)
    parser.add_argument('--tunnel-id', required=True)
    parser.add_argument('--tunnel-credentials', required=True, type=Path)
    parser.add_argument('--adopt-container', required=True)
    parser.add_argument('--credentials-from', required=True, type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r'[a-z0-9]+(?:[.-][a-z0-9]+)+', args.hostname):
        raise RuntimeError('an explicit DNS hostname is required')
    home = args.home.resolve()
    if home.is_relative_to(ROOT.parents[1]):
        raise RuntimeError('shared state must stay outside the source checkout')
    tunnel = json.loads(args.tunnel_credentials.read_text())
    if tunnel.get('TunnelID') != args.tunnel_id:
        raise RuntimeError('tunnel credentials do not match the selected tunnel')
    info = json.loads(subprocess.check_output(['docker', 'inspect', args.adopt_container]))[0]
    mounts = [m for m in info['Mounts'] if m['Destination'] == '/opt/keycloak/data' and m['Type'] == 'volume']
    if len(mounts) != 1 or not info['Config']['Image'].endswith('keycloak:26.8.2'):
        raise RuntimeError('source is not the expected Keycloak with a persistent data volume')
    volume = mounts[0]['Name']
    home.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(home, 0o700)
    # Never overwrite shared credentials with newly generated local credentials.
    credentials = home / 'credentials.json'
    if not credentials.exists():
        private(credentials, args.credentials_from.read_text())
    secrets = json.loads(credentials.read_text())
    if (home / 'compose.yaml').exists():
        raise RuntimeError('shared service already configured; use its independent compose/systemd commands')
    install_themes(home)
    subprocess.run(['docker', 'stop', args.adopt_container], check=True, stdout=subprocess.DEVNULL)
    backup = home / ('backup-' + datetime.datetime.now(datetime.timezone.utc).strftime('%Y%m%dT%H%M%SZ'))
    backup.mkdir(mode=0o700)
    subprocess.run(['docker', 'cp', args.adopt_container + ':/opt/keycloak/data', str(backup)], check=True)
    # The legacy container must not restart against the same H2 files after reboot.
    subprocess.run(['docker', 'update', '--restart=no', args.adopt_container], check=True, stdout=subprocess.DEVNULL)
    shutil.copyfile(ROOT / 'compose.shared.yaml', home / 'compose.yaml')
    private(home / '.env', 'KC_BOOTSTRAP_ADMIN_PASSWORD=' + secrets['bootstrap_password'] + '\n'
            + 'KC_PUBLIC_URL=https://' + args.hostname + '\nKC_DATA_VOLUME=' + volume + '\n')
    subprocess.run(['docker', 'compose', '-f', str(home / 'compose.yaml'), 'up', '-d'], cwd=home, check=True)
    private(home / 'tunnel-credentials.json', args.tunnel_credentials.read_text())
    private(home / 'cloudflared.json', json.dumps({
        'tunnel': args.tunnel_id, 'credentials-file': str(home / 'tunnel-credentials.json'),
        'ingress': [{'hostname': args.hostname, 'service': 'http://127.0.0.1:18080'}, {'service': 'http_status:404'}],
    }, indent=2))
    private(home / 'shared.json', json.dumps({'issuer': 'https://' + args.hostname + '/realms/gva-local',
            'volume': volume, 'sourceContainer': args.adopt_container, 'backup': str(backup)}, indent=2))
    cloudflared = shutil.which('cloudflared')
    if not cloudflared:
        raise RuntimeError('cloudflared is required')
    # Persist a real user unit: no reference to the worktree or preview scripts.
    unit = Path.home() / '.config/systemd/user/gva-shared-auth-tunnel.service'
    unit.parent.mkdir(parents=True, exist_ok=True)
    def quote(value):
        return '"' + str(value).replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%') + '"'
    command = [cloudflared, 'tunnel', '--config', home / 'cloudflared.json', '--no-autoupdate',
               '--protocol', 'http2', 'run', args.tunnel_id]
    unit.write_text('[Unit]\nDescription=Shared 致慧 Keycloak tunnel\nAfter=network-online.target\n'
                    '[Service]\nExecStart=' + ' '.join(map(quote, command))
                    + '\nRestart=on-failure\nRestartSec=2\n[Install]\nWantedBy=default.target\n')
    subprocess.run(['systemctl', '--user', 'daemon-reload'], check=True)
    subprocess.run(['systemctl', '--user', 'enable', '--now', unit.name], check=True)
    print(json.dumps({'issuer': 'https://' + args.hostname + '/realms/gva-local',
                      'backup': str(backup), 'volume': volume, 'status': 'started'}, indent=2))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print('Shared Keycloak setup failed:', error, file=sys.stderr)
        sys.exit(1)
