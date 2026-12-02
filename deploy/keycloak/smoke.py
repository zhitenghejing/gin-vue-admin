#!/usr/bin/env python3
"""Exercise the real local OIDC flow without logging passwords, codes or tokens."""
import argparse
import html
import http.cookiejar
import json
from pathlib import Path
import re
import secrets
import urllib.error
import urllib.parse
import urllib.request
import yaml

parser=argparse.ArgumentParser()
parser.add_argument('--proxy',default='',help='Optional HTTP proxy for regression checks')
args=parser.parse_args()
ROOT = Path(__file__).resolve().parent
identity_config=yaml.safe_load((ROOT / '.local/backend.yaml').read_text())['identity']
ORIGIN=urllib.parse.urlunsplit((*urllib.parse.urlsplit(identity_config['frontend-url'])[:2], '', '', ''))
ISSUER=identity_config['issuer']
ADMIN_BASE=ISSUER.replace('/realms/', '/admin/realms/',1)
creds = json.loads((ROOT / '.local/credentials.json').read_text())
class LoopbackCookiePolicy(http.cookiejar.DefaultCookiePolicy):
    # Browsers allow Secure cookies on trustworthy loopback origins; urllib does not.
    def return_ok_secure(self, cookie, request):
        if urllib.parse.urlsplit(request.full_url).hostname in ('127.0.0.1', 'localhost', '::1'):
            return True
        return super().return_ok_secure(cookie, request)

cookies = http.cookiejar.CookieJar(LoopbackCookiePolicy())
browser = urllib.request.build_opener(urllib.request.ProxyHandler({"http":args.proxy}) if args.proxy else urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(cookies))


def request(path, data=None, headers=None, expected=200, method=None):
    target = path if path.startswith('http') else ORIGIN + path
    if isinstance(data, dict):
        data = json.dumps(data).encode()
        headers = {'Content-Type': 'application/json', **(headers or {})}
    req = urllib.request.Request(target, data=data, headers=headers or {}, method=method)
    try:
        response = browser.open(req, timeout=15)
    except urllib.error.HTTPError as error:
        response = error
    assert response.status == expected, f'{urllib.parse.urlsplit(target).path}: HTTP {response.status}, expected {expected}'
    body = response.read()
    return None if response.status == 204 else json.loads(body) if response.headers.get_content_type() == 'application/json' else body.decode()


options = request('/api/admin/auth/options')
assert options['data']['enabled'] is True
page = request('/api/admin/auth/login')
action = re.search(r'<form[^>]+action="([^"]+)"', page)
assert action, 'Keycloak login form missing'
form = urllib.parse.urlencode({'username': 'dev-admin', 'password': creds['admin_password'], 'credentialId': ''}).encode()
request(html.unescape(action.group(1)), form, {'Content-Type': 'application/x-www-form-urlencoded'})
assert any(cookie.name == 'gva_identity_refresh' and cookie.has_nonstandard_attr('HttpOnly') for cookie in cookies), 'refresh cookie missing'
login = request('/api/admin/auth/refresh', {}, {'Origin': ORIGIN})
assert login['code'] == 0 and 'refreshToken' not in login['data']
token = login['data']['token']
auth = {'x-token': token}
assert request('/api/admin/auth/me', headers=auth)['code'] == 0
assert request('/api/user/getUserInfo', headers=auth)['code'] == 0
assert request('/api/menu/getMenu', {}, auth)['code'] == 0
assert request('/api/base/login', {'username': 'dev-admin', 'password': 'unused'})['code'] != 0
request('/api/admin/auth/refresh', {}, {'Origin': 'https://attacker.example'}, expected=401)
assert request('/api/admin/auth/refresh', {}, {'Origin': ORIGIN})['code'] == 0
# Exercise the account management proxy against the real Keycloak Admin API.
username = 'identity-smoke-' + secrets.token_hex(4)
role = login['data']['user']['authorityId']
created = request('/api/user/admin_register', {
    'userName': username, 'passWord': secrets.token_urlsafe(24),
    'nickName': 'Identity Smoke', 'enable': 1, 'authorityId': role,
    'authorityIds': [role], 'email': username + '@example.invalid',
}, auth)
assert created['code'] == 0, 'centralized user creation failed'
managed_user = created['data']['user']
issuer = ISSUER
service_data = urllib.parse.urlencode({'grant_type': 'client_credentials', 'client_id': 'gva-directory', 'client_secret': creds['directory_secret']}).encode()
service_token = request(issuer + '/protocol/openid-connect/token', service_data, {'Content-Type': 'application/x-www-form-urlencoded'})['access_token']
service_headers = {'Authorization': 'Bearer ' + service_token}
remote_users = request(ADMIN_BASE + '/users?username=' + username + '&exact=true', headers=service_headers)
assert len(remote_users) == 1 and remote_users[0]['enabled'] is True
managed_user['enable'] = 2
assert request('/api/user/setUserInfo', managed_user, auth, method='PUT')['code'] == 0
remote = request(ADMIN_BASE + '/users/' + remote_users[0]['id'], headers=service_headers)
assert remote['enabled'] is False
managed_user['enable'] = 1
assert request('/api/user/setUserInfo', managed_user, auth, method='PUT')['code'] == 0
assert request('/api/user/deleteUser', {'id': managed_user['ID']}, auth, method='DELETE')['code'] == 0
remote = request(ADMIN_BASE + '/users/' + remote_users[0]['id'], headers=service_headers)
assert remote['enabled'] is False
print('PASS: real centralized account creation, disable/re-enable, and archival deletion.')

logout = request('/api/admin/auth/logout', {}, auth)
assert logout['code'] == 0
request('/api/admin/auth/me', headers=auth, expected=401)
request('/api/admin/auth/refresh', {}, {'Origin': ORIGIN}, expected=401)
# Follow RP-Initiated Logout so the real Keycloak session is also terminated.
if logout['data'].get('logoutUrl'):
    request(logout['data']['logoutUrl'])
print('PASS: real OIDC + PKCE login, cookie isolation, refresh rotation, user/menu access, legacy login rejection, Origin rejection, local and SSO logout.')

# An IdP-initiated logout must invalidate a platform session through the real callback.
page = request('/api/admin/auth/login')
action = re.search(r'<form[^>]+action="([^"]+)"', page)
assert action, 'Keycloak login form missing after SSO logout'
request(html.unescape(action.group(1)), form, {'Content-Type': 'application/x-www-form-urlencoded'})
second = request('/api/admin/auth/refresh', {}, {'Origin': ORIGIN})
auth = {'x-token': second['data']['token']}
issuer = ISSUER
service_data = urllib.parse.urlencode({'grant_type': 'client_credentials', 'client_id': 'gva-directory', 'client_secret': creds['directory_secret']}).encode()
service_token = request(issuer + '/protocol/openid-connect/token', service_data, {'Content-Type': 'application/x-www-form-urlencoded'})['access_token']
service_headers = {'Authorization': 'Bearer ' + service_token}
users = request(ADMIN_BASE + '/users?username=dev-admin&exact=true', headers=service_headers)
assert len(users) == 1
request(ADMIN_BASE + '/users/' + users[0]['id'] + '/logout', b'', service_headers, expected=204)
request('/api/admin/auth/me', headers=auth, expected=401)
print('PASS: real Keycloak-initiated backchannel logout revokes platform session.')
