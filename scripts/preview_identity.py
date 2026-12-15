#!/usr/bin/env python3
"""Opt an initialized preview into the independent shared Keycloak realm."""
import argparse
import base64
import hashlib
import hmac
from html.parser import HTMLParser
import http.cookiejar
import ipaddress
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


class IdentityHTTPError(RuntimeError):
    def __init__(self, status, path):
        super().__init__(f'identity HTTP {status} at {path}')
        self.status = status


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


def origin_url(value, development_http_host=''):
    url = urllib.parse.urlsplit(value)
    allowed_http = False
    if url.scheme == 'http' and development_http_host and url.hostname == development_http_host:
        address = ipaddress.ip_address(development_http_host)
        private_ranges = ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')
        allowed_http = url.port is not None and 1024 <= url.port <= 65535 and any(
            address in ipaddress.ip_network(subnet) for subnet in private_ranges)
    if (url.scheme != 'https' and not allowed_http) or not url.hostname or url.username or url.password or url.path not in ('', '/') or url.query or url.fragment:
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
            raise IdentityHTTPError(response.status, urllib.parse.urlsplit(url).path)
        body = response.read()
        return json.loads(body) if body and response.headers.get_content_type() == 'application/json' else body


class LoginForm(HTMLParser):
    def __init__(self, page, form_id='kc-form-login'):
        super().__init__()
        self.form_id = form_id
        self.action = None
        if isinstance(page, bytes):
            self.feed(page.decode())

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == 'form' and attrs.get('id') == self.form_id:
            self.action = attrs.get('action')


def login_action(issuer, form):
    realm = urllib.parse.urlsplit(issuer)
    action = urllib.parse.urlsplit(form.action or '')
    if (action.scheme != 'https' or action[:2] != realm[:2] or action.username or action.password or action.fragment
            or action.path != realm.path.rstrip('/') + '/login-actions/authenticate'):
        raise RuntimeError('expected a login form from the configured Keycloak origin and realm')
    return form.action


def totp_code(secret, timestamp):
    try:
        seed = ''.join(secret.split()).rstrip('=').upper()
        key = base64.b32decode(seed + '=' * (-len(seed) % 8))
        if not key:
            raise ValueError
    except (AttributeError, TypeError, ValueError):
        raise RuntimeError('preview Keycloak OTP secret must be Base32') from None
    counter = int(timestamp // 30).to_bytes(8, byteorder='big')
    digest = hmac.digest(key, counter, 'sha1')
    offset = digest[-1] & 0xF
    code = int.from_bytes(digest[offset:offset + 4], 'big') & 0x7FFFFFFF
    return f'{code % 1_000_000:06d}'


def finish_otp(opener, issuer, form, otp_secret):
    for attempt in range(2):
        action = login_action(issuer, form)
        now = time.time()
        next_tick = (int(now // 30) + 1) * 30
        if next_tick - now < 2:
            time.sleep(next_tick - now + 0.1)
            now = time.time()
        code = totp_code(otp_secret, now)
        body = urllib.parse.urlencode({'otp': code}).encode()
        page = fetch(opener, action, body, {'Content-Type': 'application/x-www-form-urlencoded'})
        form = LoginForm(page, 'kc-otp-login-form')
        if form.action is None:
            return
        if attempt == 0:
            # A previous probe may already have used this time step.
            time.sleep(max(0, (int(now // 30) + 1) * 30 - time.time()) + 0.1)
    raise RuntimeError('Keycloak did not accept the preview one-time code')


def login(origin, issuer, username, password, https_proxy=None, start_origin=None, *, otp_secret=None):
    for attempt in range(3):
        try:
            return login_once(origin, issuer, username, password, https_proxy, start_origin, otp_secret=otp_secret)
        except (OSError, IdentityHTTPError) as error:
            if attempt == 2 or isinstance(error, IdentityHTTPError) and error.status not in (502, 503, 504):
                raise
            # Start a fresh transaction/browser instead of replaying a one-time
            # authorization code or a rotated refresh credential after I/O loss.
            time.sleep(0.2)


def login_once(origin, issuer, username, password, https_proxy=None, start_origin=None, *, otp_secret=None):
    opener = browser(https_proxy)
    page = fetch(opener, (start_origin or origin) + '/api/admin/auth/login')
    action = login_action(issuer, LoginForm(page))
    form = urllib.parse.urlencode({'username': username, 'password': password, 'credentialId': ''}).encode()
    page = fetch(opener, action, form, {'Content-Type': 'application/x-www-form-urlencoded'})
    challenge = LoginForm(page, 'kc-otp-login-form')
    if challenge.action is not None:
        if otp_secret is None:
            raise RuntimeError('Keycloak requires OTP for this preview probe')
        finish_otp(opener, issuer, challenge, otp_secret)
    elif otp_secret is not None:
        raise RuntimeError('Keycloak did not present the expected preview OTP challenge')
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
    origin = origin_url(settings['origin'], config.get('development-http-host', ''))
    opener, value = login(origin, config['issuer'], settings['username'], credentials['password'], settings.get('httpsProxy'),
                          otp_secret=credentials.get('otpSecret'))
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


def client_config(client, origin, development_http_host=''):
    origin = origin_url(origin, development_http_host)
    return {'clientId': client, 'name': client, 'enabled': True, 'protocol': 'openid-connect',
            'publicClient': False, 'standardFlowEnabled': True, 'directAccessGrantsEnabled': False,
            'implicitFlowEnabled': False, 'serviceAccountsEnabled': False,
            'redirectUris': [origin + '/api/admin/auth/callback'], 'webOrigins': [origin],
            'defaultClientScopes': ['profile', 'email', 'roles'],
            'attributes': {'pkce.code.challenge.method': 'S256',
                           'login_theme': 'gva-console',
                           'post.logout.redirect.uris': origin + '/',
                           'backchannel.logout.url': origin + '/api/admin/auth/backchannel-logout',
                           'backchannel.logout.session.required': 'true',
                           'backchannel.logout.revoke.offline.tokens': 'true'}}


def preserved_settings(home, origin, old_identity, issuer):
    """Keep explicitly enabled portal services when refreshing this same client."""
    if old_identity.get('issuer') and old_identity['issuer'] != issuer:
        raise RuntimeError('issuer change requires explicit identity migration')
    metadata = home / 'identity.json'
    previous = json.loads(metadata.read_text()) if metadata.exists() else {}
    site = {key: value for key, value in previous.items() if key.startswith('siteControl')}
    if site and previous.get('origin') != origin:
        raise RuntimeError('site control origin change requires explicit migration')
    preview.site_control_environment(site)
    retained = ('require-company-admission', 'console-mfa-acr', 'directory-base-url', 'encryption-key',
                'default-authority-id', 'auto-provision')
    # InitDB writes a disabled identity block with zero values. Only an
    # already-configured realm has a provisioning policy to carry forward.
    policy = {key: old_identity[key] for key in retained if key in old_identity and old_identity.get('issuer')}
    return site, policy


def configure(args):
    home = preview.directory()
    record = preview.load()
    if not record or not record.get('ready'):
        raise RuntimeError('initialize this preview with make preview first')
    import preview_network
    network = preview_network.config(home)
    if not network or not (network.get('hostname') or network.get('lanOnly')):
        raise RuntimeError('configure a stable named HTTPS preview tunnel or LAN-only preview first')
    lan_origin = f'http://{network["host"]}:{network["port"]}'
    development_http_host = network['host'] if network.get('lanOnly') else ''
    origin = origin_url(lan_origin, development_http_host) if development_http_host else origin_url('https://' + network['hostname'])
    shared = args.shared_home.resolve()
    shared_settings = json.loads((shared / 'shared.json').read_text())
    issuer = shared_settings['issuer']
    config_file = home / 'config.yaml'
    original = config_file.read_text()
    config = read_config(config_file)
    site, policy = preserved_settings(home, origin, config.get('identity', {}), issuer)
    if network.get('identityRelay') is True:
        preview_network.ensure_identity_relay(home)
        https_proxy = network['httpsProxy']
    else:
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
    definition = client_config(identifier, origin, development_http_host)
    # The shared local container reaches this owned LAN gateway without public
    # DNS/proxy dependencies. Browser redirects stay on the configured origin.
    definition['attributes']['backchannel.logout.url'] = lan_origin + '/api/admin/auth/backchannel-logout'
    if found:
        if theme := found[0].get('attributes', {}).get('login_theme'):
            definition['attributes']['login_theme'] = theme
        remote_id = found[0]['id']
        kc('/clients/' + remote_id, definition, method='PUT', expected=204)
    else:
        kc('/clients', definition, expected=201)
        remote_id = kc('/clients?' + urllib.parse.urlencode({'clientId': identifier}))[0]['id']
    secret = kc('/clients/' + remote_id + '/client-secret')['value']
    config['identity'] = {'enabled': True, 'auto-provision': True, 'default-authority-id': 999001, **policy,
                          'issuer': issuer, 'client-id': identifier, 'client-secret': secret,
                          'service-client-id': 'gva-directory', 'service-client-secret': credentials['directory_secret'],
                          'encryption-key': policy.get('encryption-key') or base64.b64encode(secrets.token_bytes(32)).decode(),
                          'redirect-url': origin + '/api/admin/auth/callback',
                          'frontend-url': origin + '/#/auth/callback', 'logout-redirect-url': origin + '/'}
    if development_http_host:
        config['identity']['development-http-host'] = development_http_host
    preview.stop(record)
    identity_path = home / 'identity.json'
    original_identity = json.loads(identity_path.read_text()) if identity_path.exists() else None
    try:
        preview.private_json(config_file, config)
        for operation in (['--migrate'], ['--init-login-role'], ['--user-id', '1', '--subject', selected]):
            subprocess.run(['go', 'run', './cmd/identity', '--config', str(config_file)] + operation,
                           cwd=preview.ROOT / 'server', check=True, stdout=sys.stderr,
                           env={**preview.os.environ, 'GVA_IDENTITY_HTTP_PROXY': https_proxy or ''})
        preview.private_json(home / 'identity.json', {**site, 'origin': origin, 'username': check_credentials['username'],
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
        if original_identity is not None:
            preview.private_json(identity_path, original_identity)
        else:
            identity_path.unlink(missing_ok=True)
        preview.spawn(record)
        raise
    print(json.dumps({'issuer': issuer, 'clientId': identifier, 'origin': origin,
                      'status': 'configured; run make preview to start'}, indent=2))


def configure_site_oidc(home, mfa_flow):
    metadata = json.loads((home / 'identity.json').read_text())
    if not metadata.get('siteControlAdminIds'):
        raise RuntimeError('enable site control before configuring its customer portal')
    issuer = read_config(home / 'config.yaml')['identity']['issuer']
    if not issuer.endswith('/realms/gva-local'):
        raise RuntimeError('site OIDC preview expects the shared gva-local realm')
    origin = origin_url(metadata['origin'])
    shared = Path(metadata['sharedHome'])
    credentials = json.loads((shared / 'credentials.json').read_text())
    opener = browser(metadata.get('httpsProxy'))
    base = issuer.split('/realms/', 1)[0]
    form = urllib.parse.urlencode({'grant_type': 'password', 'client_id': 'admin-cli', 'username': 'bootstrap-admin',
                                  'password': credentials['bootstrap_password']}).encode()
    token = fetch(opener, base + '/realms/master/protocol/openid-connect/token', form,
                  {'Content-Type': 'application/x-www-form-urlencoded'})['access_token']
    admin = issuer.replace('/realms/', '/admin/realms/', 1)

    def kc(path, body=None, expected=200, method=None):
        headers = {'Authorization': 'Bearer ' + token}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers['Content-Type'] = 'application/json'
        return fetch(opener, admin + path, data, headers, method=method, expected=expected)

    def client(identifier):
        return kc('/clients?' + urllib.parse.urlencode({'clientId': identifier}))

    directory = client(read_config(home / 'config.yaml')['identity']['service-client-id'])[0]['id']
    realm_management = client('realm-management')[0]['id']
    service_account = kc(f'/clients/{directory}/service-account-user')['id']
    roles_url = f'/users/{service_account}/role-mappings/clients/{realm_management}'
    if not any(role['name'] == 'create-client' for role in kc(roles_url)):
        role = kc(f'/clients/{realm_management}/roles/create-client')
        kc(roles_url, [role], expected=204)

    identifier = metadata['clientId'] + '-customers'
    callback = origin + '/api/site-control/customer/callback'
    existing = client(identifier)
    flows = [flow for flow in kc('/authentication/flows') if flow['topLevel'] and flow['alias'] == mfa_flow]
    if len(flows) != 1:
        raise RuntimeError('select an existing Keycloak browser flow that enforces level-2 MFA')
    client_definition = {'clientId': identifier, 'name': '致慧客户站点', 'enabled': True, 'protocol': 'openid-connect',
                         'publicClient': False, 'standardFlowEnabled': True, 'directAccessGrantsEnabled': False,
                         'implicitFlowEnabled': False, 'serviceAccountsEnabled': False, 'redirectUris': [callback],
                         'fullScopeAllowed': False, 'defaultClientScopes': ['basic', 'profile', 'acr'],
                         'attributes': {'pkce.code.challenge.method': 'S256', 'acr.loa.map': '{"mfa":2}', 'default.acr.values': 'mfa'},
                         'authenticationFlowBindingOverrides': {'browser': flows[0]['id']}}
    if not existing:
        kc('/clients', client_definition, expected=201)
        existing = client(identifier)
    if len(existing) != 1 or existing[0].get('redirectUris') != [callback] or existing[0].get('publicClient'):
        raise RuntimeError('customer portal client conflicts with the configured preview origin')
    if existing[0].get('authenticationFlowBindingOverrides') != client_definition['authenticationFlowBindingOverrides']:
        kc('/clients/' + existing[0]['id'], client_definition, method='PUT', expected=204)
    client_path = '/clients/' + existing[0]['id']
    default_scopes = kc(client_path + '/default-client-scopes')
    if not any(scope['name'] == 'acr' for scope in default_scopes):
        acr = next(scope for scope in kc('/client-scopes') if scope['name'] == 'acr')
        kc(client_path + '/default-client-scopes/' + acr['id'], method='PUT', expected=204)
    secret = kc(client_path + '/client-secret')['value']
    portal_file = home / 'customer-site-oidc.json'
    preview.private_json(portal_file, {'clientId': identifier, 'clientSecret': secret, 'requiredACR': 'mfa',
                                       'browserFlowId': flows[0]['id']})
    preview.private_json(home / 'identity.json', {**metadata, 'siteControlCustomerOIDCConfig': str(portal_file)})
    print(json.dumps({'customerURL': origin + '/api/site-control/customer', 'clientId': identifier}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--shared-home', type=Path, default=Path.home() / '.local/state/gva-keycloak')
    parser.add_argument('--admin-username', help='Explicit shared account bound to local administrator ID 1')
    parser.add_argument('--site-control-oidc', action='store_true', help='Prepare the customer portal for an existing site-control preview')
    parser.add_argument('--customer-mfa-flow', help='Keycloak browser flow that verifies level-2 MFA for customer access')
    args = parser.parse_args()
    with preview.locked():
        if args.site_control_oidc:
            if not args.customer_mfa_flow:
                parser.error('--customer-mfa-flow is required when configuring the customer portal')
            configure_site_oidc(preview.directory(), args.customer_mfa_flow)
        else:
            if not args.admin_username:
                parser.error('--admin-username is required when configuring the platform identity')
            configure(args)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        print('Preview identity configuration failed:', error, file=sys.stderr)
        sys.exit(1)
