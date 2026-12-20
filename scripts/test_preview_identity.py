import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import preview
import preview_identity as identity


class IdentityPreviewTests(unittest.TestCase):
    def test_vpn_alert_http_requires_private_address_and_port(self):
        alert = {'socket': '/private/run/alerts.sock', 'origin': 'http://10.10.12.1:9444'}
        cfg = {'siteControlAdminIds': [1], 'siteControlAlertVPN': alert}
        env = preview.site_control_environment(cfg)
        self.assertEqual(env['GVA_SITE_ALERT_VPN_ORIGIN'], alert['origin'])
        for origin in ('http://example.test:9444', 'http://8.8.8.8:9444', 'http://127.0.0.1:9444',
                       'http://10.10.12.1', 'http://10.10.12.1:9444/path', 'http://u@10.10.12.1:9444'):
            with self.subTest(origin=origin), self.assertRaises(RuntimeError):
                preview.site_control_environment({**cfg, 'siteControlAlertVPN': {**alert, 'origin': origin}})

    def test_vpn_alert_https_needs_machine_tls(self):
        alert = {'socket': '/private/run/alerts.sock', 'origin': 'https://10.10.12.1:9444'}
        cfg = {'siteControlAdminIds': [1], 'siteControlAlertVPN': alert}
        with self.assertRaises(RuntimeError):
            preview.site_control_environment(cfg)
        cfg['siteControlMachineTLS'] = {'bind': '127.0.0.1:30445', 'certificateFile': '/p/control.crt',
                                       'keyFile': '/p/control.key', 'clientCAFile': '/p/ca.crt'}
        env = preview.site_control_environment(cfg)
        self.assertEqual(env['GVA_SITE_ALERT_VPN_BIND'], 'unix:/private/run/alerts.sock')
        self.assertEqual(env['GVA_SITE_ALERT_VPN_ORIGIN'], alert['origin'])
        for bad in ({'socket': '/private/run/control.sock'}, {'origin': 'ftp://10.10.12.1:9444'}):
            with self.assertRaises(RuntimeError):
                preview.site_control_environment({**cfg, 'siteControlAlertVPN': {**alert, **bad}})

    def test_site_control_machine_tls_is_bound_to_preview_loopback(self):
        tls = {'bind': '127.0.0.1:30442', 'certificateFile': '/preview/control.crt',
               'keyFile': '/preview/control.key', 'clientCAFile': '/preview/ca.crt'}
        env = preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlMachineTLS': tls})
        self.assertEqual(env['GVA_SITE_CONTROL_TLS_BIND'], tls['bind'])
        self.assertEqual(env['GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE'], tls['clientCAFile'])
        self.assertNotIn('GVA_SITE_CONTROL_TLS_CLIENT_CA_KEY_FILE', env)
        tls['clientCAKeyFile'] = '/preview/site-ca.key'
        env = preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlMachineTLS': tls})
        self.assertEqual(env['GVA_SITE_CONTROL_TLS_CLIENT_CA_KEY_FILE'], tls['clientCAKeyFile'])
        tls['bind'] = '0.0.0.0:30442'
        with self.assertRaisesRegex(RuntimeError, 'loopback'):
            preview.site_control_environment({'siteControlAdminIds': [1], 'siteControlMachineTLS': tls})

    def test_site_automation_config_survives_refresh(self):
        cfg = {'siteControlAdminIds': [1], 'siteControlAutomationConfig': '/preview/automation.json'}
        self.assertEqual(preview.site_control_environment(cfg)['GVA_SITE_AUTOMATION_CONFIG'],
                         '/preview/automation.json')
        with self.assertRaisesRegex(RuntimeError, 'absolute'):
            preview.site_control_environment({**cfg, 'siteControlAutomationConfig': 'relative.json'})

    def test_unused_blank_identity_does_not_override_first_enable_defaults(self):
        with tempfile.TemporaryDirectory() as tmp:
            before = {'enabled': False, 'issuer': '', 'auto-provision': False, 'default-authority-id': 0,
                      'require-company-admission': False, 'encryption-key': ''}
            self.assertEqual(identity.preserved_settings(Path(tmp), 'https://preview.test', before, 'https://auth.test'), ({}, {}))

    def test_reconfiguration_preserves_portal_and_enrollment_on_same_origin_only(self):
        origin = 'https://preview.test'
        previous = {'origin': origin, 'username': 'previous', 'siteControlAdminIds': [1],
                    'siteControlWechatConfig': '/private/mini.json',
                    'siteControlVPNHub': {'controlDir': '/private/vpn'},
                    'siteControlAutomationConfig': '/private/onboarding.json'}
        prior_identity = {'issuer': 'https://auth.test', 'require-company-admission': True,
                          'console-mfa-acr': 'custom', 'encryption-key': 'private-test-key',
                          'client-secret': 'old-secret', 'development-http-host': 'old-host'}
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            preview.private_json(home / 'identity.json', previous)
            settings, policy = identity.preserved_settings(home, origin, prior_identity, prior_identity['issuer'])
            self.assertEqual(settings, {k: v for k, v in previous.items() if k.startswith('siteControl')})
            self.assertEqual(policy, {'require-company-admission': True, 'console-mfa-acr': 'custom',
                                      'encryption-key': 'private-test-key'})
            with self.assertRaisesRegex(RuntimeError, 'origin'):
                identity.preserved_settings(home, 'https://other.test', prior_identity, prior_identity['issuer'])
            with self.assertRaisesRegex(RuntimeError, 'issuer'):
                identity.preserved_settings(home, origin, prior_identity, 'https://other.test')
            preview.private_json(home / 'identity.json', {**previous, 'siteControlWechatConfig': 'relative'})
            with self.assertRaisesRegex(RuntimeError, 'absolute'):
                identity.preserved_settings(home, origin, prior_identity, prior_identity['issuer'])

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

    def test_preview_shared_vpn_catalog_has_no_local_management(self):
        profile = {'siteControlAdminIds': [1], 'siteControlVPNHub': {'profilesFile': '/test/vpn-servers.json'}}
        self.assertEqual(preview.site_control_environment(profile), {
            'GVA_SITE_CONTROL_ENABLED': 'true', 'GVA_SITE_CONTROL_ADMIN_USER_IDS': '1',
            'GVA_SITE_CONTROL_VIEW_ROLE_IDS': '', 'GVA_SITE_VPN_SERVER_PROFILES': '/test/vpn-servers.json',
        })
        profile['siteControlVPNHub']['controlDir'] = '/test/manage'
        with self.assertRaises(RuntimeError):
            preview.site_control_environment(profile)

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

    def test_preview_acceptance_requires_configured_mini_program_route(self):
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            wechat = home / 'wechat.json'
            wechat.write_text(json.dumps({'enableSSO': True, 'localUserId': '941440ab-6fd3-4c3e-9530-665bd8134182'}))
            (home / 'credentials.json').write_text('{}')
            (home / 'identity.json').write_text(json.dumps({'siteControlAdminIds': [1],
                'siteControlVPNHub': {'enrollmentFile': '/test/vpn.json'}, 'siteControlWechatConfig': str(wechat)}))
            record = {'source': {'fingerprint': 'same'}, 'indexSha256': preview.hashlib.sha256(b'index').hexdigest()}
            replies = {'/': (200, b'index'), '/api/health': (200, b'"ok"'),
                '/api/init/checkdb': (200, b'{"code":0,"data":{"needInit":false}}'), '/api/user/getUserInfo': (401, b''),
                '/api/site-control/overview': (401, b''), '/api/site-vpn/enroll': (200, b'{"code":7}'),
                '/api/site-wechat/mini/auth-options': (404, b'404 page not found')}
            with patch.object(preview, 'directory', return_value=home), \
                 patch.object(preview, 'owns_process', return_value=True), \
                 patch.object(preview, 'source_identity', return_value={'fingerprint': 'same'}), \
                 patch.object(preview, 'request', side_effect=lambda record, path, *args: replies[path]), \
                 patch.object(identity, 'check') as identity_check:
                with self.assertRaisesRegex(RuntimeError, 'mini/auth-options.*HTTP 404'):
                    preview.check(record, login=True)
                replies['/api/site-wechat/mini/auth-options'] = (200, b'{"code":0,"data":{"sso":true,"localPassword":false}}')
                with self.assertRaisesRegex(RuntimeError, 'configured mini program login methods'):
                    preview.check(record, login=True)
                replies['/api/site-wechat/mini/auth-options'] = (200, b'{"code":0,"data":{"sso":true,"localPassword":true}}')
                preview.check(record, login=True)
                identity_check.assert_called_once_with(record)
                (home / 'data').mkdir()
                with preview.sqlite3.connect(home / 'data/preview.db') as db:
                    db.execute('create table site_wechat_settings (channel text, enabled boolean)')
                    db.execute("insert into site_wechat_settings values ('mobile', false)")
                db.close()
                replies['/api/site-wechat/mini/auth-options'] = (503, '{"code":503,"msg":"小程序渠道未启用或配置暂不可用"}'.encode())
                preview.check(record, login=True)


if __name__ == '__main__':
    unittest.main()
