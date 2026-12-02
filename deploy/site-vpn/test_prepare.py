import ipaddress
from pathlib import Path
import tempfile
import unittest
import uuid

from prepare import prepare, unique_fields


class HubConfigurationTest(unittest.TestCase):
    def setUp(self):
        self.config_dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.config_dir.cleanup)
        self.output = Path(self.config_dir.name) / 'hub'
        self.site = str(uuid.uuid4())
        self.registry = {'protocol': 'udp', 'remotePort': 1194, 'sites': {self.site: '10.253.17.10'}}

    def render(self):
        prepare(self.registry, ipaddress.IPv4Network('10.253.17.0/24'),
                ipaddress.IPv4Address('192.168.100.20'), 8443, self.output)

    def test_renders_fixed_profiles_and_prunes_removed_site(self):
        self.render()
        profile = self.output / 'ccd' / self.site
        self.assertEqual(profile.read_text(), 'ifconfig-push 10.253.17.10 255.255.255.0\n')
        server = (self.output / 'server.conf').read_text()
        self.assertIn('server 10.253.17.0 255.255.255.0 nopool\n', server)
        self.assertIn('local 192.168.100.20\n', server)
        self.assertIn('disable-dco\n', server)
        self.assertIn('ccd-exclusive\n', server)
        self.assertIn('tmp-dir /run\n', server)
        self.assertNotIn('client-to-client', server)
        self.assertNotIn('redirect-gateway', server)
        self.assertEqual((self.output / 'site-port').read_text(), '8443\n')
        self.registry['sites'] = {}
        self.render()
        self.assertFalse(profile.exists())

    def test_rejects_reserved_duplicate_and_foreign_addresses_before_writes(self):
        for address in ('10.253.17.0', '10.253.17.1', '10.253.17.10', '10.253.17.255', '10.253.18.20'):
            with self.subTest(address=address):
                self.registry['sites'][str(uuid.uuid4())] = address
                with self.assertRaisesRegex(ValueError, 'reserved, duplicate or out-of-subnet'):
                    self.render()
                self.registry['sites'] = {self.site: '10.253.17.10'}
                self.assertFalse(self.output.exists())

    def test_rejects_unsafe_site_id_and_duplicate_json_key(self):
        self.registry['sites'] = {'../server.conf': '10.253.17.12'}
        with self.assertRaisesRegex(ValueError, 'canonical GVA UUID'):
            self.render()
        self.assertFalse(self.output.exists())
        with self.assertRaisesRegex(ValueError, 'duplicate JSON field'):
            unique_fields([('site', 'first'), ('site', 'second')])


if __name__ == '__main__':
    unittest.main()
