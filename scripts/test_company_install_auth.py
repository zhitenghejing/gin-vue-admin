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

    def test_fresh_install_defaults_to_password_acr(self):
        plan = installer.resolve_install_plan(self.values, None)

        self.assertEqual(plan[AUTH_MODE], 'password')
        self.assertEqual(plan[AUTH_ACR], 'company-password')
        self.assertEqual(self.values[AUTH_MODE], 'password')
        self.assertEqual(self.values[AUTH_ACR], 'company-password')

    def test_company_theme_update_and_missing_background(self):
        with tempfile.TemporaryDirectory() as temp:
            login = Path(temp) / 'login'
            shutil.copytree(INSTALL_DIR.parent / 'keycloak/themes/gva-console/login', login)
            initial = installer.console_theme_digest(login)
            self.assertEqual(initial, installer.console_theme_digest(login))
            image = login / 'resources/scene/rack-wide-dark.webp'
            image.write_bytes(b'updated')
            self.assertNotEqual(initial, installer.console_theme_digest(login))
            image.unlink()
            with self.assertRaisesRegex(ValueError, 'rack-wide-dark.webp'):
                installer.console_theme_digest(login)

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
            )
            kc = keycloak_with_browser_flow('gva-console-password')
            with (patch.object(bootstrap, 'Keycloak', return_value=kc),
                  patch.object(bootstrap, 'ensure_client', side_effect=['browser', 'directory']) as ensure,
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
