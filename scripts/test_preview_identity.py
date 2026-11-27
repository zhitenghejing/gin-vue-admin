import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import preview
import preview_identity as identity


class IdentityPreviewTests(unittest.TestCase):
    def test_exact_callbacks_and_no_password_grant(self):
        definition = identity.client_config('preview-a', 'https://example.test/')
        self.assertEqual(definition['redirectUris'], ['https://example.test/api/admin/auth/callback'])
        self.assertEqual(definition['webOrigins'], ['https://example.test'])
        self.assertFalse(definition['directAccessGrantsEnabled'])
        self.assertFalse(definition['publicClient'])
        self.assertEqual(definition['attributes']['pkce.code.challenge.method'], 'S256')
        self.assertEqual(definition['attributes']['post.logout.redirect.uris'], 'https://example.test/')
        self.assertEqual(definition['attributes']['backchannel.logout.url'],
                         'https://example.test/api/admin/auth/backchannel-logout')
        self.assertNotIn('*', json.dumps(definition))

    def test_non_https_and_non_origin_are_rejected(self):
        for value in ['http://example.test', 'https://user@example.test', 'https://example.test/path',
                      'https://example.test/?q=x', 'https://example.test/#fragment']:
            with self.subTest(value=value), self.assertRaises(RuntimeError):
                identity.origin_url(value)

    def test_separate_state_directories_have_separate_clients(self):
        self.assertNotEqual(identity.client_id(Path('/state/first/worktree')),
                            identity.client_id(Path('/state/second/worktree')))

    def test_login_credentials_only_sent_to_configured_issuer(self):
        page = b'<form id="kc-form-login" action="https://attacker.test/capture"></form>'
        with patch.object(identity, 'fetch', return_value=page) as fetch:
            with self.assertRaisesRegex(RuntimeError, 'configured Keycloak origin'):
                identity.login('https://preview.test', 'https://auth.test/realms/test', 'user', 'secret')
            self.assertEqual(fetch.call_count, 1)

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
