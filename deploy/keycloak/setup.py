#!/usr/bin/env python3
"""Generate local-only credentials and a realm import; never print credentials."""
import argparse
import ipaddress
import base64
import json
import os
from pathlib import Path
import secrets
from customer_policy import bootstrap_profile

parser=argparse.ArgumentParser()
parser.add_argument('--host',default='127.0.0.1',help='Literal loopback or private LAN IP for local development')
args=parser.parse_args()
ip=ipaddress.ip_address(args.host)
if ip.version!=4 or not (ip.is_loopback or ip.is_private):
    raise SystemExit('Host must be an IPv4 loopback/private address')
host=str(ip)
origin='http://'+host+':18081'
root = Path(__file__).resolve().parent
local = root / '.local'
local.mkdir(mode=0o700, exist_ok=True)
(local / 'import').mkdir(mode=0o700, exist_ok=True)
credentials_path = local / 'credentials.json'
if credentials_path.exists():
    credentials = json.loads(credentials_path.read_text())
else:
    credentials = {name: secrets.token_urlsafe(32) for name in (
        'bootstrap_password', 'admin_password', 'client_secret', 'directory_secret', 'jwt_key')}
    credentials['encryption_key'] = base64.b64encode(secrets.token_bytes(32)).decode()
    credentials_path.write_text(json.dumps(credentials, indent=2) + '\n')
    os.chmod(credentials_path, 0o600)
realm = {
    'realm': 'gva-local', 'enabled': True, 'sslRequired': 'none',
    'registrationAllowed': False, 'resetPasswordAllowed': True,
    'verifyEmail': False, 'registrationEmailAsUsername': False,
    'components': {
        'org.keycloak.userprofile.UserProfileProvider': [{
            'name': 'declarative-user-profile', 'providerId': 'declarative-user-profile',
            'config': {'kc.user.profile.config': [json.dumps(bootstrap_profile())]},
        }],
    },
    'accessTokenLifespan': 300, 'ssoSessionIdleTimeout': 1800,
    'ssoSessionMaxLifespan': 28800,
    'clients': [
        {
            'clientId': 'gva-admin', 'enabled': True, 'protocol': 'openid-connect',
            'publicClient': False, 'secret': credentials['client_secret'],
            'standardFlowEnabled': True, 'directAccessGrantsEnabled': False,
            'implicitFlowEnabled': False, 'serviceAccountsEnabled': False,
            'redirectUris': [origin+'/api/admin/auth/callback'],
            'webOrigins': [origin],
            'attributes': {
                'login_theme': 'gva-console',
                'pkce.code.challenge.method': 'S256',
                'post.logout.redirect.uris': origin+'/*',
                'backchannel.logout.url': 'http://host.docker.internal:18888/admin/auth/backchannel-logout',
                'backchannel.logout.session.required': 'true',
            },
        },
        {
            'clientId': 'gva-directory', 'enabled': True, 'protocol': 'openid-connect',
            'publicClient': False, 'secret': credentials['directory_secret'],
            'standardFlowEnabled': False, 'directAccessGrantsEnabled': False,
            'serviceAccountsEnabled': True,
            'defaultClientScopes': ['roles', 'profile', 'email', 'kc-admin-api'],
        },
    ],
    'users': [
        {'username': 'dev-admin', 'enabled': True, 'firstName': '本地管理员', 'lastName': 'Admin',
         'email': 'dev-admin@example.invalid', 'emailVerified': True,
         'credentials': [{'type': 'password', 'value': credentials['admin_password'], 'temporary': False}]},
        {'username': 'service-account-gva-directory', 'enabled': True,
         'serviceAccountClientId': 'gva-directory',
         'clientRoles': {'realm-management': ['query-users', 'view-users', 'manage-users', 'create-client']}},
    ],
}
path = local / 'import' / 'gva-local-realm.json'
path.write_text(json.dumps(realm, ensure_ascii=False, indent=2) + '\n')
os.chmod(path, 0o600)
env = root / '.env'
env.write_text('KC_BOOTSTRAP_ADMIN_PASSWORD=' + credentials['bootstrap_password'] + '\nGVA_IDENTITY_HOST='+host+'\n')
os.chmod(env, 0o600)
print('本地 Keycloak 配置已生成；凭据保存在 .local/credentials.json（权限 0600）。')
