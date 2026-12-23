from contextlib import redirect_stdout
import importlib.util
from io import StringIO
import json
from pathlib import Path
import shutil
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch


INSTALL_DIR = Path(__file__).resolve().parents[1] / 'deploy/company-install'
AUTH_MODE = 'GVA_IDENTITY_CONSOLE_AUTH_MODE'
AUTH_ACR = 'GVA_IDENTITY_CONSOLE_MFA_ACR'


def load_module(name, filename):
    spec = importlib.util.spec_from_file_location(name, INSTALL_DIR / filename)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


installer = load_module('company_install', 'install.py')
bootstrap = load_module('company_keycloak_bootstrap', 'bootstrap-keycloak.py')


def keycloak_with_browser_flow(alias, with_otp=False):
    executions = [
        {'id': 'cookie', 'level': 0, 'requirement': 'ALTERNATIVE', 'providerId': 'auth-cookie'},
        {'id': 'forms', 'level': 0, 'requirement': 'ALTERNATIVE', 'authenticationFlow': True},
        {'id': 'password', 'level': 1, 'requirement': 'CONDITIONAL', 'authenticationFlow': True},
        {'id': 'loa-1', 'level': 2, 'requirement': 'REQUIRED',
         'providerId': 'conditional-level-of-authentication', 'authenticationConfig': 'loa-1'},
        {'id': 'username-password', 'level': 2, 'requirement': 'REQUIRED',
         'providerId': 'auth-username-password-form'},
    ]
    if with_otp:
        executions += [
            {'id': 'otp', 'level': 1, 'requirement': 'CONDITIONAL', 'authenticationFlow': True},
            {'id': 'loa-2', 'level': 2, 'requirement': 'REQUIRED',
             'providerId': 'conditional-level-of-authentication', 'authenticationConfig': 'loa-2'},
            {'id': 'otp-form', 'level': 2, 'requirement': 'REQUIRED', 'providerId': 'auth-otp-form'},
        ]
    responses = {
        '': {'realm': 'shared', 'attributes': {}},
        '/authentication/flows': [{'id': 'console-browser-flow', 'alias': alias, 'topLevel': True}],
        f'/authentication/flows/{alias}/executions': executions,
        '/authentication/config/loa-1': {'config': {'loa-condition-level': '1'}},
        '/authentication/config/loa-2': {'config': {'loa-condition-level': '2'}},
        '/client-scopes': [{'id': 'acr-id', 'name': 'acr', 'protocolMappers': [
            {'protocolMapper': 'oidc-acr-mapper', 'config': {'id.token.claim': 'true'}},
        ]}],
        '/clients/browser/default-client-scopes': [{'id': 'acr-id', 'name': 'acr'}],
        '/clients/browser/client-secret': {'value': 'test-browser-secret'},
        '/clients/directory/client-secret': {'value': 'test-directory-secret'},
        '/clients/nightingale/client-secret': {'value': 'test-site-secret'},
    }
    kc = Mock()
    kc.handle.side_effect = lambda path='': responses[path]
    kc.named.return_value = {'id': 'company-admin-subject', 'enabled': True, 'attributes': {}}
    return kc


class CompanyInstallAuthTest(unittest.TestCase):
    def setUp(self):
        self.values = {
            'KEYCLOAK_MODE': 'existing',
            'KC_ISSUER': 'https://auth.example.test/realms/shared',
            'GVA_PUBLIC_URL': 'https://gva.example.test',
            'COMPANY_PROJECT_NAME': 'gva-test',
            'GVA_INITIAL_ADMIN_USERNAME': 'company-admin',
            'GVA_IDENTITY_CLIENT_ID': 'test-console',
            'GVA_IDENTITY_SERVICE_CLIENT_ID': 'test-directory',
        }

    def test_fixed_phone_callback_does_not_open_console(self):
        with tempfile.TemporaryDirectory() as temp:
            state = Path(temp)
            (state / 'edge').mkdir()
            cert = state / 'cert'
            cert.write_bytes(b'test')
            self.values.update(COMPANY_HTTPS_PORT='443', GVA_HOST='gva.example.test', GVA_TLS_CERT=str(cert))
            installer.write_nginx(self.values, state, ['192.0.2.0/24'])
            config = (state / 'edge/nginx.conf').read_text()
            self.assertIn('allow 192.0.2.0/24;\n    deny all;', config)
            self.assertIn('location = /oncall123/callback/companyPhone!notice.act {\n'
                          '      limit_except GET { deny all; }\n'
                          '      allow all;\n      proxy_pass $gva;\n    }', config)
            self.assertNotIn('$request_uri', config)

            self.values['GVA_SITE_ALERT_PUBLIC_ORIGIN'] = 'https://api.example.test'
            installer.write_nginx(self.values, state, ['192.0.2.0/24'])
            config = (state / 'edge/nginx.conf').read_text()
            console, alerts = config.split('server_name api.example.test;')
            path = 'location = /oncall123/callback/companyPhone!notice.act'
            self.assertIn(path + ' { return 404; }', console)
            self.assertIn(path + ' {\n      limit_except GET', alerts)
            self.assertIn('location = /api/site-control/alerts/ingest', alerts)
            self.assertIn('location / { return 404; }', alerts)
            self.assertNotIn('location / { proxy_pass', alerts)

    def test_fresh_install_defaults_to_password_acr(self):
        plan = installer.resolve_install_plan(self.values, None)

        self.assertEqual(plan[AUTH_MODE], 'password')
        self.assertEqual(plan[AUTH_ACR], 'company-password')
        self.assertEqual(self.values[AUTH_MODE], 'password')
        self.assertEqual(self.values[AUTH_ACR], 'company-password')

    def test_existing_install_must_not_silently_skip_new_site_registration(self):
        with tempfile.TemporaryDirectory() as temp:
            state = Path(temp)
            (state / 'keycloak-client.json').write_text('{}')
            self.values['NIGHTINGALE_LAN_CLIENTS'] = 'site-lan=https://site.example.test'
            with self.assertRaisesRegex(ValueError, 'KEYCLOAK_ADMIN_TOKEN_FILE'):
                installer.bootstrap_keycloak(self.values, state, {})
            (state / 'nightingale-site-lan.json').write_text(json.dumps({
                'ClientId': 'site-lan', 'RedirectURL': 'https://site.example.test/callback',
                'ClientSecret': 'client-test', 'SsoAddr': self.values['KC_ISSUER'],
            }))
            with patch.object(installer.subprocess, 'run') as run:
                self.assertEqual(installer.bootstrap_keycloak(self.values, state, {}), {})
                run.assert_not_called()
            self.values['NIGHTINGALE_LAN_CLIENTS'] = 'site-lan=https://other.example.test'
            with self.assertRaisesRegex(ValueError, 'KEYCLOAK_ADMIN_TOKEN_FILE'):
                installer.bootstrap_keycloak(self.values, state, {})

    def test_lan_clients_must_have_distinct_ids_and_https_origins(self):
        def parse(raw):
            return installer.nightingale_lan_clients(dict(self.values, NIGHTINGALE_LAN_CLIENTS=raw))

        self.assertEqual(parse(''), {})
        self.assertEqual(parse('one=https://a.example.test,two=https://b.example.test:8443'),
                         {'one': 'https://a.example.test', 'two': 'https://b.example.test:8443'})
        for item in ('test-console=https://a.example.test', 'test-directory=https://b.example.test',
                     'one=https://a.example.test,one=https://b.example.test',
                     'one=https://a.example.test,two=https://A.example.test:443',
                     'one=https://gva.example.test:443', 'one=https://auth.example.test',
                     'one=http://a.example.test', 'one=https://a.example.test/',
                     'one=https://a.example.test:0', 'one=https://a.example.test:65536',
                     'one=https://@a.example.test', 'one=https://a.example.test/callback'):
            with self.subTest(item=item), self.assertRaises(ValueError):
                parse(item)

    def test_machine_listener_needs_an_explicit_address_and_all_three_files(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            config = root / 'company.env'
            cert = root / 'test.pem'
            cert.write_text('test')
            values = dict(self.values, COMPANY_STATE_DIR=root / 'state', GVA_ALLOWED_CIDRS='127.0.0.1/32',
                          GVA_TLS_KEY=cert, GVA_TLS_CERT=cert)

            def prepare():
                config.write_text(''.join(f'{k}={v}\n' for k, v in values.items()))
                return installer.prepare(config)[0]

            self.assertNotIn('COMPANY_MACHINE_TLS_DIGEST', prepare())
            values['GVA_SITE_CONTROL_TLS_BIND'] = '127.0.0.1:9443'
            with self.assertRaisesRegex(ValueError, 'TLS_CERT_FILE'):
                prepare()
            values.update(GVA_SITE_CONTROL_TLS_CERT_FILE=cert, GVA_SITE_CONTROL_TLS_KEY_FILE=cert,
                          GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE=cert)
            before = prepare()['COMPANY_MACHINE_TLS_DIGEST']
            cert.write_text('rotated')
            self.assertNotEqual(prepare()['COMPANY_MACHINE_TLS_DIGEST'], before)
            values['GVA_SITE_CONTROL_TLS_BIND'] = '0.0.0.0:9443'
            with self.assertRaisesRegex(ValueError, 'TLS_BIND'):
                prepare()

    def test_company_theme_update_and_missing_background(self):
        with tempfile.TemporaryDirectory() as temp:
            login = Path(temp) / 'login'
            shutil.copytree(INSTALL_DIR.parent / 'keycloak/themes/gva-console/login', login)
            initial = installer.login_theme_digest(login, 'gva-console')
            self.assertEqual(initial, installer.login_theme_digest(login, 'gva-console'))
            image = login / 'resources/scene/rack-wide-dark.webp'
            image.write_bytes(b'updated')
            self.assertNotEqual(initial, installer.login_theme_digest(login, 'gva-console'))
            image.unlink()
            with self.assertRaisesRegex(ValueError, 'rack-wide-dark.webp'):
                installer.login_theme_digest(login, 'gva-console')

    def test_nightingale_theme_alone_refreshes_the_managed_keycloak(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            deploy = root / 'source/deploy'
            themes = deploy / 'keycloak/themes'
            shutil.copytree(INSTALL_DIR.parent / 'keycloak/themes', themes)
            tls = root / 'test.pem'
            tls.touch()
            config = root / 'company.env'
            values = dict(self.values, KEYCLOAK_MODE='new', KC_PUBLIC_URL='https://auth.example.test',
                          COMPANY_STATE_DIR=root / 'state', GVA_ALLOWED_CIDRS='127.0.0.1/32',
                          GVA_TLS_KEY=tls, GVA_TLS_CERT=tls, KC_TLS_KEY=tls, KC_TLS_CERT=tls)
            config.write_text(''.join(f'{k}={v}\n' for k, v in values.items()))
            with patch.object(installer, 'ROOT', deploy / 'company-install'):
                before = installer.prepare(config)[0]['COMPANY_LOGIN_THEME_DIGEST']
                services = themes / 'nightingale-ops/login/resources/css/services.css'
                services.write_text('/* updated */')
                self.assertNotEqual(before, installer.prepare(config)[0]['COMPANY_LOGIN_THEME_DIGEST'])
                services.unlink()
                with self.assertRaisesRegex(ValueError, 'services.css'):
                    installer.prepare(config)

    def test_fresh_install_can_explicitly_require_mfa(self):
        self.values[AUTH_MODE] = 'mfa'

        plan = installer.resolve_install_plan(self.values, None)

        self.assertEqual(plan[AUTH_MODE], 'mfa')
        self.assertEqual(plan[AUTH_ACR], 'company-mfa')

    def test_existing_plan_without_auth_mode_retains_mfa(self):
        legacy_acr = 'legacy-company-mfa'
        existing = {**self.values, AUTH_ACR: legacy_acr}

        plan = installer.resolve_install_plan(self.values, existing)

        self.assertEqual(plan[AUTH_MODE], 'mfa')
        self.assertEqual(plan[AUTH_ACR], legacy_acr)
        self.assertEqual(self.values[AUTH_MODE], 'mfa')
        self.assertEqual(self.values[AUTH_ACR], legacy_acr)

    def test_existing_install_requires_migration_to_switch_to_password(self):
        existing = {**self.values, AUTH_ACR: 'company-mfa'}
        self.values[AUTH_MODE] = 'password'

        with self.assertRaises(ValueError):
            installer.resolve_install_plan(self.values, existing)


class CompanyKeycloakAuthTest(unittest.TestCase):
    def test_existing_client_owned_by_another_installation_is_never_reassigned(self):
        kc = Mock()
        kc.named.return_value = {'attributes': {bootstrap.CLIENT_OWNER: 'https://other.example.test'}}
        with self.assertRaisesRegex(ValueError, '占用'):
            bootstrap.ensure_client(kc, 'lan', 'https://gva.example.test', {'login_theme': 'nightingale-ops'})
        kc.handle.assert_not_called()

    def test_new_password_browser_flow_contains_only_the_password_factor(self):
        providers = {
            execution['authenticator']
            for flow in bootstrap.flow_definition(auth_mode='password')
            for execution in flow['authenticationExecutions']
            if 'authenticator' in execution
        }

        self.assertEqual(providers, {
            'auth-cookie', 'conditional-level-of-authentication', 'auth-username-password-form',
        })

    def test_password_mode_creates_a_scoped_client_on_a_shared_realm(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            token_file = root / 'admin-token'
            token_file.touch(mode=0o600)
            token_file.write_text('test.header.signature')
            output = root / 'client.json'
            args = SimpleNamespace(
                mode='existing', auth_mode='password', issuer='https://auth.example.test/realms/shared',
                gva_url='https://gva.example.test', admin_url=None, token_file=token_file,
                admin_username='company-admin', client_id='test-console', directory_client_id='test-directory',
                acr='company-password', browser_flow='gva-console-password', output=output,
                nightingale_lan_client=[('site-lan', 'https://site.example.test')],
            )
            kc = keycloak_with_browser_flow('gva-console-password')
            with (patch.object(bootstrap, 'Keycloak', return_value=kc),
                  patch.object(bootstrap, 'ensure_client', side_effect=['browser', 'directory', 'nightingale']) as ensure,
                  patch.object(bootstrap, 'ensure_directory_permissions'), redirect_stdout(StringIO())):
                bootstrap.configure(args)

            kc.request.assert_not_called()
            browser_call = ensure.call_args_list[0]
            self.assertEqual(browser_call.args[1], args.client_id)
            attributes = browser_call.args[3]
            self.assertEqual(json.loads(attributes['acr.loa.map']), {'company-password': 1})
            self.assertEqual(attributes['minimum.acr.value'], 'company-password')
            self.assertEqual(attributes['login_theme'], 'gva-console')
            self.assertEqual(browser_call.kwargs['authenticationFlowBindingOverrides'],
                             {'browser': 'console-browser-flow'})
            result = json.loads(output.read_text())
            self.assertEqual(result['consoleAuthMode'], 'password')
            self.assertEqual(result['consoleMfaAcr'], 'company-password')
            self.assertEqual(len(ensure.call_args_list), 3)
            lan = ensure.call_args_list[2]
            self.assertEqual(lan.args[1], 'site-lan')
            self.assertEqual(lan.args[3]['login_theme'], 'nightingale-ops')
            self.assertEqual(lan.args[3]['pkce.code.challenge.method'], 'S256')
            self.assertEqual(lan.kwargs['baseUrl'], 'https://site.example.test')
            self.assertEqual(lan.kwargs['redirectUris'], ['https://site.example.test/callback'])
            self.assertFalse(lan.kwargs['serviceAccountsEnabled'])
            self.assertNotIn('test-site-secret', output.read_text())
            client = root / 'nightingale-site-lan.json'
            self.assertEqual(client.stat().st_mode & 0o077, 0)
            self.assertEqual(json.loads(client.read_text()), {
                'SsoAddr': args.issuer, 'ClientId': 'site-lan', 'ClientSecret': 'test-site-secret',
                'RedirectURL': 'https://site.example.test/callback',
            })

    def test_password_mode_rejects_a_flow_that_requires_otp(self):
        kc = keycloak_with_browser_flow('with-otp', with_otp=True)

        with self.assertRaises(ValueError):
            bootstrap.effective_flow(kc, 'with-otp', 1, auth_mode='password')

    def test_mfa_mode_still_requires_a_second_factor_at_the_requested_level(self):
        kc = keycloak_with_browser_flow('with-otp', with_otp=True)
        self.assertEqual(bootstrap.effective_flow(kc, 'with-otp', 2, auth_mode='mfa'),
                         'console-browser-flow')

        kc = keycloak_with_browser_flow('password-only')
        with self.assertRaises(ValueError):
            bootstrap.effective_flow(kc, 'password-only', 2, auth_mode='mfa')


if __name__ == '__main__':
    unittest.main()
