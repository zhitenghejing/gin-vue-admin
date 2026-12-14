from hashlib import sha256
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / 'web/src/assets/login'
DEPLOY = ROOT / 'deploy/keycloak'
LOGIN = DEPLOY / 'themes/gva-console/login'
KEYCLOAK = LOGIN / 'resources/scene'


class LoginSceneTest(unittest.TestCase):
    def test_standalone_login_assets_match(self):
        """The web image and the Keycloak theme have independent build contexts."""
        names = {path.name for path in WEB.iterdir() if path.is_file()}
        self.assertEqual(names, {path.name for path in KEYCLOAK.iterdir() if path.is_file()})
        for name in names:
            with self.subTest(asset=name):
                self.assertEqual((WEB / name).read_bytes(), (KEYCLOAK / name).read_bytes())

    def test_every_layout_has_both_themes(self):
        css = (WEB / 'scene.css').read_text(encoding='utf-8')
        for layout in ('wide', 'portrait', 'mobile'):
            for theme in ('light', 'dark'):
                name = f'rack-{layout}-{theme}.webp'
                with self.subTest(asset=name):
                    self.assertIn(name, css)
                    self.assertEqual((WEB / name).read_bytes()[8:12], b'WEBP')

    def test_keycloak_styles_and_script_are_versioned(self):
        properties = (LOGIN / 'theme.properties').read_text(encoding='utf-8')
        for resource in ('css/gva-console.css', 'scene/scene.css', 'js/gva-console.js'):
            with self.subTest(asset=resource):
                digest = sha256((LOGIN / 'resources' / resource).read_bytes()).hexdigest()
                self.assertIn(f'{resource}?v={digest[:12]}', properties)

    def test_nightingale_uses_console_scene_with_its_own_brand_and_services(self):
        site = DEPLOY / 'themes/nightingale-ops/login'
        for path in KEYCLOAK.iterdir():
            self.assertEqual(path.read_bytes(), (site / 'resources/scene' / path.name).read_bytes())
        for messages in (site / 'messages').glob('*.properties'):
            self.assertIn('loginTitleHtml=致慧平台', messages.read_text(encoding='utf-8'))
        footer = (site / 'footer.ftl').read_text(encoding='utf-8')
        self.assertIn('/login?admin', footer)
        self.assertEqual(footer.count('<@service '), 3)
        self.assertEqual(footer.count('available=true'), 1)
        properties = (site / 'theme.properties').read_text(encoding='utf-8')
        for resource in ('scene/scene.css', 'css/nightingale-ops.css', 'css/services.css', 'js/nightingale-ops.js'):
            digest = sha256((site / 'resources' / resource).read_bytes()).hexdigest()
            self.assertIn(f'{resource}?v={digest[:12]}', properties)

    def test_shared_service_keeps_independent_read_only_themes(self):
        spec = importlib.util.spec_from_file_location('shared', DEPLOY / 'shared.py')
        shared = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(shared)
        compose = (DEPLOY / 'compose.shared.yaml').read_text(encoding='utf-8')
        with tempfile.TemporaryDirectory() as temp:
            home = Path(temp)
            shared.install_themes(home)
            for name in ('gva-console', 'nightingale-ops'):
                self.assertIn(f'./themes/{name}:/opt/keycloak/themes/{name}:ro', compose)
                source = DEPLOY / 'themes' / name
                for path in source.rglob('*'):
                    if path.is_file():
                        installed = home / 'themes' / name / path.relative_to(source)
                        self.assertEqual(installed.read_bytes(), path.read_bytes())

    def test_local_import_selects_the_theme_only_for_the_login_client(self):
        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            for name in ('setup.py', 'customer_policy.py'):
                shutil.copyfile(DEPLOY / name, directory / name)
            subprocess.run([sys.executable, '-B', 'setup.py'], cwd=directory, check=True,
                           stdout=subprocess.DEVNULL)
            realm = json.loads((directory / '.local/import/gva-local-realm.json').read_text())
            clients = {client['clientId']: client for client in realm['clients']}
            self.assertEqual(clients['gva-admin']['attributes']['login_theme'], 'gva-console')
            self.assertNotIn('login_theme', clients['gva-directory'].get('attributes', {}))
            self.assertNotIn('loginTheme', realm)
        for compose in (DEPLOY / 'compose.yaml', DEPLOY / 'compose.shared.yaml',
                        DEPLOY.parent / 'company-install/compose.keycloak.yaml'):
            for theme in ('gva-console', 'nightingale-ops'):
                self.assertIn(f'/themes/{theme}:/opt/keycloak/themes/{theme}:ro', compose.read_text())
