#!/usr/bin/env python3
"""Real shared-realm/two-database smoke; retains the primary preview.

Creates a temporary loopback preview and a fixture identity. Removes the
temporary preview/client and disables the fixture on completion. No DNS changes.
"""
import base64
import contextlib
import json
import os
from pathlib import Path
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.parse

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
import preview
import preview_identity as identity


def main():
    primary_home = preview.directory()
    primary_record = preview.load()
    primary_config = identity.read_config(primary_home / 'config.yaml')
    settings = json.loads((primary_home / 'identity.json').read_text())
    credentials = json.loads((Path(settings['sharedHome']) / 'credentials.json').read_text())
    cfg = primary_config['identity']
    issuer = cfg['issuer']
    origin = settings['origin']
    https_proxy = settings.get('httpsProxy')
    admin_browser = identity.browser(https_proxy)
    form = urllib.parse.urlencode({'grant_type': 'password', 'client_id': 'admin-cli',
                                  'username': 'bootstrap-admin', 'password': credentials['bootstrap_password']}).encode()
    token = None
    token_expires = 0
    admin = issuer.replace('/realms/', '/admin/realms/', 1)
    def kc(path, value=None, method=None, expected=200):
        nonlocal token, token_expires
        if time.monotonic() >= token_expires:
            value_token = identity.fetch(admin_browser, issuer.split('/realms/', 1)[0] + '/realms/master/protocol/openid-connect/token',
                                         form, {'Content-Type': 'application/x-www-form-urlencoded'})
            token = value_token['access_token']
            token_expires = time.monotonic() + value_token['expires_in'] - 10
        headers = {'Authorization': 'Bearer ' + token}
        body = None
        if value is not None:
            body = json.dumps(value).encode()
            headers['Content-Type'] = 'application/json'
        return identity.fetch(admin_browser, admin + path, body, headers, method, expected)
    temporary = Path(tempfile.mkdtemp(prefix='gva-shared-identity-'))
    old_state = preview.STATE
    remote_id = None
    subject = None
    cleanup_failed = False
    try:
        environment = {**os.environ, 'GVA_PREVIEW_STATE': str(temporary / 'state')}
        # Normal preview initialization verifies its isolated local baseline first.
        result = subprocess.run([sys.executable, '-B', 'scripts/preview.py', 'up'], cwd=ROOT,
                                env=environment, check=True, capture_output=True, text=True)
        secondary_status = json.loads(result.stdout)
        preview.STATE = temporary / 'state'
        home = preview.directory()
        record = preview.load()
        secondary_origin = secondary_status['url']
        assert record['url'] != primary_record['url'] and home != primary_home
        identifier = identity.client_id(home)
        definition = identity.client_config(identifier, secondary_origin.replace('http://', 'https://'))
        # Explicit loopback HTTP is confined to this disposable test instance.
        definition = json.loads(json.dumps(definition).replace('https://127.0.0.1:', 'http://127.0.0.1:'))
        kc('/clients', definition, expected=201)
        remote_id = kc('/clients?' + urllib.parse.urlencode({'clientId': identifier}))[0]['id']
        client_secret = kc('/clients/' + remote_id + '/client-secret')['value']
        config = identity.read_config(home / 'config.yaml')
        assert config['jwt']['signing-key'] != primary_config['jwt']['signing-key']
        config['identity'] = {**cfg, 'allow-loopback-http': True, 'client-id': identifier, 'client-secret': client_secret,
                              'encryption-key': base64.b64encode(secrets.token_bytes(32)).decode(),
                              'redirect-url': secondary_origin + '/api/admin/auth/callback',
                              'frontend-url': secondary_origin + '/#/auth/callback',
                              'logout-redirect-url': secondary_origin + '/'}
        preview.stop(record)
        preview.private_json(home / 'config.yaml', config)
        preview.private_json(home / 'identity.json', {**settings, 'origin': secondary_origin})
        for operation in ('--migrate', '--init-login-role'):
            subprocess.run(['go', 'run', './cmd/identity', '--config', str(home / 'config.yaml'), operation],
                           cwd=ROOT / 'server', check=True, capture_output=True,
                           env={**os.environ, 'GVA_IDENTITY_HTTP_PROXY': https_proxy or ''})
        preview.spawn(record)
        username = 'preview-jit-' + secrets.token_hex(5)
        password = secrets.token_urlsafe(24)
        kc('/users', {'username': username, 'enabled': True, 'emailVerified': True,
                      'firstName': 'Preview', 'lastName': 'Fixture', 'email': username + '@example.invalid',
                      'credentials': [{'type': 'password', 'value': password, 'temporary': False}]}, expected=201)
        subject = kc('/users?' + urllib.parse.urlencode({'username': username, 'exact': 'true'}))[0]['id']
        network = json.loads((primary_home / 'network.json').read_text())
        lan_origin = f'http://{network["host"]}:{network["port"]}'
        _, first = identity.login(origin, issuer, username, password, https_proxy, start_origin=lan_origin)
        _, second = identity.login(secondary_origin, issuer, username, password, https_proxy)
        for value in (first, second):
            assert value['user']['authorityId'] == 999001, 'first-login privilege escalation'
        assert preview.request(record, '/api/admin/auth/me', token=first['token'])[0] == 401
        assert preview.request(primary_record, '/api/admin/auth/me', token=second['token'])[0] == 401
        for database in (primary_home / 'data/preview.db', home / 'data/preview.db'):
            with contextlib.closing(sqlite3.connect(database)) as db:
                assert db.execute('select count(*) from identity_accounts where issuer=? and subject=?',
                                  (issuer, subject)).fetchone()[0] == 1
                assert db.execute('select count(*) from identity_accounts '
                                  'where issuer=? and subject=? and admin_user_id>0 and admin_binding_key is not null',
                                  (issuer, subject)).fetchone()[0] == 1
        _, repeated = identity.login(origin, issuer, username, password, https_proxy)
        assert repeated['user']['ID'] == first['user']['ID'], 'repeat login created a new local account'
        status, body = preview.request(primary_record, '/api/user/getUserList', {'page': 1, 'pageSize': 10}, token=first['token'])
        assert status == 403 or json.loads(body).get('code') != 0, 'minimal role accessed user administration'
        subprocess.run([sys.executable, '-B', 'scripts/preview.py', 'destroy'], cwd=ROOT,
                       env=environment, check=True, capture_output=True)
        assert preview.owns_process(primary_record), 'secondary destroy stopped primary'
        assert preview.api(primary_record, '/api/admin/auth/me', token=first['token']) is not None
        discovery = identity.fetch(admin_browser, issuer + '/.well-known/openid-configuration')
        assert discovery['issuer'] == issuer
        # Remove the stopped loopback client before checking a real IdP logout,
        # so Keycloak only notifies reachable application clients.
        kc('/clients/' + remote_id, method='DELETE', expected=204)
        remote_id = None
        kc('/users/' + subject + '/logout', {}, expected=204)
        deadline = time.monotonic() + 15
        while preview.request(primary_record, '/api/admin/auth/me', token=first['token'])[0] != 401:
            if time.monotonic() >= deadline:
                raise RuntimeError('shared Keycloak logout did not revoke the primary session')
            time.sleep(0.1)
        print('PASS: LAN entry canonicalizes before OIDC; same Keycloak subject in two isolated preview databases; JIT/minimal role/repeat login; '
              'cross-preview token rejection; secondary destroy preserves primary login and shared issuer; '
              'real Keycloak backchannel logout through the owned LAN gateway.')
    finally:
        # Always try all cleanups. Retain state for investigation if stop fails.
        try:
            environment = {**os.environ, 'GVA_PREVIEW_STATE': str(temporary / 'state')}
            subprocess.run([sys.executable, '-B', 'scripts/preview.py', 'destroy'], cwd=ROOT,
                           env=environment, check=True, capture_output=True)
        except Exception:
            cleanup_failed = True
        preview.STATE = old_state
        for path, value, method in ([('/users/' + subject, {'enabled': False}, 'PUT')] if subject else []) + \
                                  ([('/clients/' + remote_id, None, 'DELETE')] if remote_id else []):
            try:
                kc(path, value, method=method, expected=204)
            except Exception:
                cleanup_failed = True
        if cleanup_failed:
            raise RuntimeError('temporary preview cleanup failed; state retained at ' + str(temporary))
        shutil.rmtree(temporary)


if __name__ == '__main__':
    main()
