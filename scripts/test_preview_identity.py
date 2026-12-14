import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import preview
import preview_identity as identity


class IdentityPreviewTests(unittest.TestCase):
    def test_site_control_machine_tls_is_bound_to_preview_loopback(self):
        tls = {'bind': '127.0.0.1:30442', 'certificateFile': '/preview/control.crt',
               'keyFile': '/preview/control.key', 'clientCAFile': '/preview/ca.crt'}
        env = preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlMachineTLS': tls})
        self.assertEqual(env['GVA_SITE_CONTROL_TLS_BIND'], tls['bind'])
        self.assertEqual(env['GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE'], tls['clientCAFile'])
        tls['bind'] = '0.0.0.0:30442'
        with self.assertRaisesRegex(RuntimeError, 'loopback'):
            preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlMachineTLS': tls})

    def test_exact_callbacks_and_no_password_grant(self):
        definition = identity.client_config('preview-a', 'https://example.test/')
        self.assertEqual(definition['redirectUris'], ['https://example.test/api/admin/auth/callback'])
        self.assertEqual(definition['webOrigins'], ['https://example.test'])
        self.assertFalse(definition['directAccessGrantsEnabled'])
        self.assertFalse(definition['publicClient'])
        self.assertEqual(definition['attributes']['pkce.code.challenge.method'], 'S256')
        self.assertEqual(definition['attributes']['login_theme'], 'gva-console')
        self.assertEqual(definition['attributes']['post.logout.redirect.uris'], 'https://example.test/')
        self.assertEqual(definition['attributes']['backchannel.logout.url'],
                         'https://example.test/api/admin/auth/backchannel-logout')
        self.assertNotIn('*', json.dumps(definition))

    def test_non_https_and_non_origin_are_rejected(self):
        for value in ['http://example.test', 'https://user@example.test', 'https://example.test/path',
                      'https://example.test/?q=x', 'https://example.test/#fragment']:
            with self.subTest(value=value), self.assertRaises(RuntimeError):
                identity.origin_url(value)

    def test_explicit_lan_origin_uses_the_exact_private_host_and_port(self):
        lan = 'http://192.168.0.152:30412'
        definition = identity.client_config('preview-lan', lan, development_http_host='192.168.0.152')
        self.assertEqual(definition['redirectUris'], [lan + '/api/admin/auth/callback'])
        self.assertEqual(definition['webOrigins'], [lan])
        for value, host in [(lan, ''), (lan, '192.168.0.153'), ('http://192.168.0.152', '192.168.0.152'),
                            ('http://192.0.2.1:30412', '192.0.2.1')]:
            with self.subTest(value=value, host=host), self.assertRaises(RuntimeError):
                identity.origin_url(value, development_http_host=host)

    def test_separate_state_directories_have_separate_clients(self):
        self.assertNotEqual(identity.client_id(Path('/state/first/worktree')),
                            identity.client_id(Path('/state/second/worktree')))

    def test_login_credentials_only_sent_to_configured_issuer(self):
        page = b'<form id="kc-form-login" action="https://attacker.test/capture"></form>'
        with patch.object(identity, 'fetch', return_value=page) as fetch:
            with self.assertRaisesRegex(RuntimeError, 'configured Keycloak origin'):
                identity.login('https://preview.test', 'https://auth.test/realms/test', 'user', 'secret')
            self.assertEqual(fetch.call_count, 1)

    def test_transient_gateway_failure_restarts_a_login_without_retrying_denials(self):
        failure = identity.IdentityHTTPError(503, '/api/admin/auth/refresh')
        result = object()
        args = ('https://preview.test', 'https://auth.test/realms/test', 'user', 'secret')
        with patch.object(identity, 'login_once', side_effect=[failure, result]) as login, patch.object(identity.time, 'sleep'):
            self.assertIs(identity.login(*args), result)
            self.assertEqual(login.call_count, 2)
        denial = identity.IdentityHTTPError(401, '/api/admin/auth/refresh')
        with patch.object(identity, 'login_once', side_effect=denial) as login:
            with self.assertRaises(identity.IdentityHTTPError):
                identity.login(*args)
            login.assert_called_once()

    def test_probe_completes_keycloak_otp_challenge(self):
        issuer = 'https://auth.test/realms/test'
        action = issuer + '/login-actions/authenticate'
        password_form = f'<form id="kc-form-login" action="{action}"></form>'.encode()
        otp_form = f'<form id="kc-otp-login-form" action="{action}?execution=otp"></form>'.encode()
        refresh = SimpleNamespace(name='gva_identity_refresh', has_nonstandard_attr=lambda name: name == 'HttpOnly')
        opener = SimpleNamespace(handlers=[SimpleNamespace(cookiejar=[refresh])])
        with patch.object(identity, 'browser', return_value=opener), \
             patch.object(identity.time, 'time', return_value=58), \
             patch.object(identity, 'fetch', side_effect=[password_form, otp_form, b'', {'code': 0, 'data': {'token': 'test-token'}}]) as fetch:
            result = identity.login('https://preview.test', issuer, 'test-user', 'test-password',
                                    otp_secret='GEZDGNBV GY3TQOJQ GEZDGNBV GY3TQOJQ')
        self.assertIs(result[0], opener)
        self.assertEqual(fetch.call_args_list[2].args[1:3], (action + '?execution=otp', b'otp=287082'))

    def test_probe_will_not_send_otp_to_other_realm_or_skip_it(self):
        issuer = 'https://auth.test/realms/test'
        password_form = f'<form id="kc-form-login" action="{issuer}/login-actions/authenticate"></form>'.encode()
        for other in ('https://auth.test/realms/other/login-actions/authenticate', 'https://untrusted.test/otp', ''):
            page = f'<form id="kc-otp-login-form" action="{other}"></form>'.encode() if other else b'<p>Callback</p>'
            with self.subTest(other=other), patch.object(identity, 'fetch', side_effect=[password_form, page]) as fetch:
                with self.assertRaises(RuntimeError):
                    identity.login('https://preview.test', issuer, 'test-user', 'test-password', otp_secret='INVALID')
                self.assertEqual(fetch.call_count, 2)

    def test_preview_enables_site_control_from_explicit_profile(self):
        self.assertEqual(preview.site_control_environment({}), {})
        self.assertEqual(preview.site_control_environment({'siteControlAdminIds': [1, 42], 'siteControlViewRoleIds': [888]}), {
            'GVA_SITE_CONTROL_ENABLED': 'true', 'GVA_SITE_CONTROL_ADMIN_USER_IDS': '1,42', 'GVA_SITE_CONTROL_VIEW_ROLE_IDS': '888',
        })
        for profile in ({'siteControlViewRoleIds': [888]}, {'siteControlAdminIds': []},
                        {'siteControlAdminIds': [True]}, {'siteControlAdminIds': ['7']},
                        {'siteControlAdminIds': [1], 'siteControlViewRoleIds': '888'}):
            with self.subTest(profile=profile), self.assertRaises(RuntimeError):
                preview.site_control_environment(profile)
        env = preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlWechatConfig': '/test/wechat.json'})
        self.assertEqual(env['GVA_SITE_WECHAT_CONFIG'], '/test/wechat.json')
        with self.assertRaises(RuntimeError):
            preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlWechatConfig': 'wechat.json'})

    def test_identity_check_replaces_disabled_password_login(self):
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            (home / 'credentials.json').write_text('{}')
            (home / 'config.yaml').write_text('{"identity":{"enabled":true}}')
            (home / 'identity.json').write_text('{}')
            record = {'source': {'fingerprint': 'same'}, 'indexSha256': preview.hashlib.sha256(b'index').hexdigest()}
            def request(record, path, *args, **kwargs):
                return {'/': (200, b'index'), '/api/health': (200, b'"ok"'),
                        '/api/user/getUserInfo': (401, b'') }[path]
            with patch.object(preview, 'directory', return_value=home), \
                 patch.object(preview, 'owns_process', return_value=True), \
                 patch.object(preview, 'source_identity', return_value={'fingerprint': 'same'}), \
                 patch.object(preview, 'request', side_effect=request), \
                 patch.object(preview, 'api', return_value={'needInit': False}) as api, \
                 patch.object(identity, 'check') as check:
                preview.check(record, login=True)
                check.assert_called_once_with(record)
                self.assertNotIn('/api/base/login', [c.args[1] for c in api.call_args_list])

    def test_status_points_to_usable_identity_credentials(self):
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            profile = {'username': 'dev-admin', 'credentialsFile': '/shared/credentials.json',
                       'origin': 'https://preview.test'}
            (home / 'identity.json').write_text(json.dumps(profile))
            record = {'url': 'http://127.0.0.1:43210', 'buildId': 'a' * 32,
                      'source': {'fingerprint': 'same'}, 'binarySha256': 'digest'}
            with patch.object(preview, 'directory', return_value=home), \
                 patch.object(preview, 'load', return_value=record), \
                 patch.object(preview, 'owns_process', return_value=False), \
                 patch.object(preview, 'source_identity', return_value={'fingerprint': 'same'}):
                result = preview.status()
                self.assertEqual(result['authentication'], 'keycloak')
                self.assertEqual(result['credentialsFile'], '/shared/credentials.json')
                self.assertEqual(result['loginOrigin'], 'https://preview.test')


if __name__ == '__main__':
    unittest.main()
