#!/usr/bin/env python3
"""Opt an initialized preview into the independent shared Keycloak realm."""
import argparse
import base64
import hashlib
from html.parser import HTMLParser
import http.cookiejar
import json
from pathlib import Path
import secrets
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

import preview

AGENT = 'GVA-Preview-Probe/1.0'


def read_config(path):
    text = Path(path).read_text()
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        # InitDB and the existing settings API write YAML via Viper. Keep the
        # default preview tooling stdlib-only; Keycloak tools already need YAML.
        try:
            import yaml
        except ImportError as error:
            raise RuntimeError('Keycloak configuration requires PyYAML (python3-yaml)') from error
        return yaml.safe_load(text)


def origin_url(value):
    url = urllib.parse.urlsplit(value)
    if url.scheme != 'https' or not url.hostname or url.username or url.password or url.path not in ('', '/') or url.query or url.fragment:
        raise RuntimeError('identity preview requires an explicit HTTPS origin')
    return urllib.parse.urlunsplit((url.scheme, url.netloc, '', '', ''))


def browser(https_proxy=None):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({'https': https_proxy} if https_proxy else {}),
                                        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    opener.addheaders = [('User-Agent', AGENT)]
    return opener


def fetch(opener, url, data=None, headers=None, method=None, expected=200):
    request = urllib.request.Request(url, data=data, headers=headers or {}, method=method)
    try:
        response = opener.open(request, timeout=30)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        if response.status != expected:
            # Query strings and bodies can contain secrets; never echo them.
            raise RuntimeError(f'identity HTTP {response.status} at {urllib.parse.urlsplit(url).path}')
        body = response.read()
        return json.loads(body) if body and response.headers.get_content_type() == 'application/json' else body


class LoginForm(HTMLParser):
    def __init__(self, page):
        super().__init__()
        self.action = None
        self.feed(page.decode())

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == 'form' and attrs.get('id') == 'kc-form-login':
            self.action = attrs.get('action')


def login(origin, issuer, username, password, https_proxy=None, start_origin=None):
    for attempt in range(3):
        try:
            return login_once(origin, issuer, username, password, https_proxy, start_origin)
        except OSError:
            if attempt == 2:
                raise
            # Start a fresh transaction/browser instead of replaying a one-time
            # authorization code or a rotated refresh credential after I/O loss.
            time.sleep(0.2)


def login_once(origin, issuer, username, password, https_proxy=None, start_origin=None):
    opener = browser(https_proxy)
    page = fetch(opener, (start_origin or origin) + '/api/admin/auth/login')
    action = LoginForm(page).action
    if not action or urllib.parse.urlsplit(action)[:2] != urllib.parse.urlsplit(issuer)[:2]:
        raise RuntimeError('expected a login form from the configured Keycloak origin')
    form = urllib.parse.urlencode({'username': username, 'password': password, 'credentialId': ''}).encode()
    fetch(opener, action, form, {'Content-Type': 'application/x-www-form-urlencoded'})
    cookies = [cookie for handler in opener.handlers if hasattr(handler, 'cookiejar') for cookie in handler.cookiejar]
    if not any(cookie.name == 'gva_identity_refresh' and cookie.has_nonstandard_attr('HttpOnly') for cookie in cookies):
        raise RuntimeError('Keycloak login did not reach the platform callback; verify credentials and required actions')
    value = fetch(opener, origin + '/api/admin/auth/refresh', b'{}',
                  {'Content-Type': 'application/json', 'Origin': origin})
    if value.get('code') != 0 or not value.get('data', {}).get('token'):
        raise RuntimeError('OIDC login/refresh failed')
    return opener, value['data']


def check(record):
    home = preview.directory()
    config = read_config(home / 'config.yaml')['identity']
    settings = json.loads((home / 'identity.json').read_text())
    credentials = json.loads(Path(settings['credentialsFile']).read_text())
    origin = origin_url(settings['origin'])
    opener, value = login(origin, config['issuer'], settings['username'], credentials['password'], settings.get('httpsProxy'))
    token = value['token']
    # Check both the public route and the owned loopback build with the issued token.
    preview.api(record, '/api/user/getUserInfo', token=token)
    user = fetch(opener, origin + '/api/user/getUserInfo', headers={'x-token': token})
    if user.get('code') != 0:
        raise RuntimeError('identity user access failed')
    legacy = preview.api(record, '/api/admin/auth/options')
    if not legacy['enabled']:
        raise RuntimeError('identity mode is not enabled')
    status, body = preview.request(record, '/api/base/login', {'username': 'admin', 'password': 'unused'})
    if status == 200 and json.loads(body).get('code') == 0:
        raise RuntimeError('legacy password entry is still enabled')
    fetch(opener, origin + '/api/admin/auth/logout', b'{}',
          {'Content-Type': 'application/json', 'Origin': origin, 'x-token': token})
    # Do not trigger realm-wide SSO logout: other preview sessions may be active.
    status, _ = preview.request(record, '/api/admin/auth/me', token=token)
    if status != 401:
        raise RuntimeError('preview logout did not revoke its session')


def client_id(home):
    # Include the state root as well as the checkout: explicit secondary instances
    # of the same source must also receive different confidential clients.
    return 'gva-preview-' + hashlib.sha256(str(home.resolve()).encode()).hexdigest()[:20]


def client_config(client, origin):
    origin = origin_url(origin)
    return {'clientId': client, 'name': client, 'enabled': True, 'protocol': 'openid-connect',
            'publicClient': False, 'standardFlowEnabled': True, 'directAccessGrantsEnabled': False,
            'implicitFlowEnabled': False, 'serviceAccountsEnabled': False,
            'redirectUris': [origin + '/api/admin/auth/callback'], 'webOrigins': [origin],
            'defaultClientScopes': ['profile', 'email', 'roles'],
            'attributes': {'pkce.code.challenge.method': 'S256',
                           'post.logout.redirect.uris': origin + '/',
                           'backchannel.logout.url': origin + '/api/admin/auth/backchannel-logout',
                           'backchannel.logout.session.required': 'true',
                           'backchannel.logout.revoke.offline.tokens': 'true'}}


def configure(args):
    home = preview.directory()
    record = preview.load()
    if not record or not record.get('ready'):
        raise RuntimeError('initialize this preview with make preview first')
    import preview_network
    network = preview_network.config(home)
    if not network or not network.get('hostname'):
        raise RuntimeError('configure a stable named HTTPS preview tunnel first')
    origin = origin_url('https://' + network['hostname'])
    shared = args.shared_home.resolve()
    shared_settings = json.loads((shared / 'shared.json').read_text())
    issuer = shared_settings['issuer']
    https_proxy = shared_settings.get('httpsProxy')
    credentials_file = shared / 'credentials.json'
    credentials = json.loads(credentials_file.read_text())
    opener = browser(https_proxy)
    base = issuer.split('/realms/', 1)[0]
    data = urllib.parse.urlencode({'grant_type': 'password', 'client_id': 'admin-cli',
                                  'username': 'bootstrap-admin', 'password': credentials['bootstrap_password']}).encode()
    token = fetch(opener, base + '/realms/master/protocol/openid-connect/token', data,
                  {'Content-Type': 'application/x-www-form-urlencoded'})['access_token']
    admin = issuer.replace('/realms/', '/admin/realms/', 1)
    def kc(path, value=None, method=None, expected=200):
        headers = {'Authorization': 'Bearer ' + token}
        body = None
        if value is not None:
            headers['Content-Type'] = 'application/json'
            body = json.dumps(value).encode()
        return fetch(opener, admin + path, body, headers, method, expected)
    # This is an explicit bootstrap selection, never an automatic username merge.
    users = kc('/users?' + urllib.parse.urlencode({'username': args.admin_username, 'exact': 'true'}))
    if len(users) != 1 or not users[0]['enabled']:
        raise RuntimeError('explicit bootstrap Keycloak account must exist and be enabled')
    selected = users[0]['id']
    check_file = shared / 'preview-check-credentials.json'
    if not check_file.exists():
        check_username = 'gva-preview-check'
        found_users = kc('/users?' + urllib.parse.urlencode({'username': check_username, 'exact': 'true'}))
        if found_users:
            raise RuntimeError('preview check account already exists but its private credentials are missing; recover them explicitly')
        password = secrets.token_urlsafe(32)
        kc('/users', {'username': check_username, 'enabled': True, 'emailVerified': True,
                      'firstName': 'Preview', 'lastName': 'Check', 'email': check_username + '@example.invalid',
                      'credentials': [{'type': 'password', 'value': password, 'temporary': False}]}, expected=201)
        preview.private_json(check_file, {'username': check_username, 'password': password})
    check_credentials = json.loads(check_file.read_text())
    identifier = client_id(home)
    found = kc('/clients?' + urllib.parse.urlencode({'clientId': identifier}))
    definition = client_config(identifier, origin)
    # The shared local container reaches this owned LAN gateway without public
    # DNS/proxy dependencies. Browser redirects remain on the HTTPS origin.
    definition['attributes']['backchannel.logout.url'] = f'http://{network["host"]}:{network["port"]}/api/admin/auth/backchannel-logout'
    if found:
        remote_id = found[0]['id']
        kc('/clients/' + remote_id, definition, method='PUT', expected=204)
    else:
        kc('/clients', definition, expected=201)
        remote_id = kc('/clients?' + urllib.parse.urlencode({'clientId': identifier}))[0]['id']
    secret = kc('/clients/' + remote_id + '/client-secret')['value']
    config_file = home / 'config.yaml'
    original = config_file.read_text()
    config = read_config(config_file)
    old_identity = config.get('identity', {})
    if old_identity.get('issuer') and old_identity['issuer'] != issuer:
        raise RuntimeError('issuer change requires explicit identity migration')
    config['identity'] = {'enabled': True, 'auto-provision': True, 'default-authority-id': 999001,
                          'issuer': issuer, 'client-id': identifier, 'client-secret': secret,
                          'service-client-id': 'gva-directory', 'service-client-secret': credentials['directory_secret'],
                          'encryption-key': old_identity.get('encryption-key') or base64.b64encode(secrets.token_bytes(32)).decode(),
                          'redirect-url': origin + '/api/admin/auth/callback',
                          'frontend-url': origin + '/#/auth/callback', 'logout-redirect-url': origin + '/'}
    preview.stop(record)
    try:
        preview.private_json(config_file, config)
        for operation in (['--migrate'], ['--init-login-role'], ['--user-id', '1', '--subject', selected]):
            subprocess.run(['go', 'run', './cmd/identity', '--config', str(config_file)] + operation,
                           cwd=preview.ROOT / 'server', check=True, stdout=sys.stderr,
                           env={**preview.os.environ, 'GVA_IDENTITY_HTTP_PROXY': https_proxy or ''})
        preview.private_json(home / 'identity.json', {'origin': origin, 'username': check_credentials['username'],
                                                    'adminUsername': args.admin_username, 'sharedHome': str(shared),
                                                    'credentialsFile': str(check_file), 'clientId': identifier,
                                                    'httpsProxy': https_proxy})
        if https_proxy:
            network['httpsProxy'] = https_proxy
            preview.private_json(home / 'network.json', network)
    except Exception:
        # BindAdmin refuses conflicting bindings; no overwrite of prior identities.
        # Preserve the exact original YAML/JSON rather than converting again.
        with open(config_file, 'w') as stream:
            stream.write(original)
        preview.spawn(record)
        raise
    print(json.dumps({'issuer': issuer, 'clientId': identifier, 'origin': origin,
                      'status': 'configured; run make preview to start'}, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--shared-home', type=Path, default=Path.home() / '.local/state/gva-keycloak')
    parser.add_argument('--admin-username', required=True, help='Explicit shared account bound to local administrator ID 1')
    args = parser.parse_args()
    with preview.locked():
        configure(args)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print('Preview identity configuration failed:', error, file=sys.stderr)
        sys.exit(1)
