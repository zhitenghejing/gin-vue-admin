#!/usr/bin/env python3
"""Derive a local backend config from an existing config and a prepared test database."""
import argparse
import ipaddress
import json
import os
from pathlib import Path
import yaml

parser = argparse.ArgumentParser()
parser.add_argument('--base-config', type=Path, required=True)
parser.add_argument('--database', required=True, help='Existing, isolated local test database')
parser.add_argument('--host',default='127.0.0.1',help='Loopback or private LAN IPv4 address')
args = parser.parse_args()
ip=ipaddress.ip_address(args.host)
if ip.version!=4 or not (ip.is_loopback or ip.is_private): raise SystemExit('Host must be loopback/private IPv4')
host=str(ip)
origin='http://'+host+':18081'
local = Path(__file__).resolve().parent / '.local'
credentials = json.loads((local / 'credentials.json').read_text())
config = yaml.safe_load(args.base_config.read_text())
database_type = config['system']['db-type']
if database_type not in ('mysql', 'pgsql', 'sqlite', 'mssql', 'oracle'):
    raise SystemExit('Unsupported database type')
config[database_type]['db-name'] = args.database
config['system'].update({'addr': 18888, 'router-prefix': '', 'disable-auto-migrate': False})
config['jwt'].update({'signing-key': credentials['jwt_key'], 'issuer': 'gva-local-identity'})
config['identity'] = {
    'enabled': True, 'allow-loopback-http': ip.is_loopback,
    'auto-provision': True, 'default-authority-id': 999001,
    'development-http-host': '' if ip.is_loopback else host,
    'issuer': origin+'/keycloak/realms/gva-local',
    'client-id': 'gva-admin', 'client-secret': credentials['client_secret'],
    'service-client-id': 'gva-directory', 'service-client-secret': credentials['directory_secret'],
    'redirect-url': origin+'/api/admin/auth/callback',
    'frontend-url': origin+'/#/auth/callback',
    'logout-redirect-url': origin+'/#/login',
    'encryption-key': credentials['encryption_key'],
}
config['zap']['director'] = str(local / 'logs')
path = local / 'backend.yaml'
path.write_text(yaml.safe_dump(config, allow_unicode=True))
os.chmod(path, 0o600)
print('Local backend configuration created: .local/backend.yaml (0600).')

# Keep the front-end listener aligned with the configured identity origin.
web_env = Path(__file__).resolve().parents[2] / 'web/.env.identity.local'
existing = web_env.read_text().splitlines() if web_env.exists() else []
existing = [line for line in existing if not line.startswith('VITE_LISTEN_HOST=')]
web_env.write_text('\n'.join(existing + ['VITE_LISTEN_HOST='+host]) + '\n')
