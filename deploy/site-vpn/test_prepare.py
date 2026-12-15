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

    def test_alert_ingress_is_opt_in_and_uses_the_hub_address(self):
        subnet = ipaddress.IPv4Network('10.253.17.0/24')
        bind = ipaddress.IPv4Address('192.168.100.20')
        prepare(self.registry, subnet, bind, 8443, self.output, 9444)
        ingress = self.output / 'alert-ingress'
        self.assertEqual(ingress.read_text(), '10.253.17.1 10.253.17.0/24 9444\n')
        for invalid_port in (0, 65536, 8443):
            with self.assertRaisesRegex(ValueError, 'valid alert port'):
                prepare(self.registry, subnet, bind, 8443, self.output, invalid_port)
        self.registry['protocol'] = 'tcp'
        with self.assertRaisesRegex(ValueError, 'valid alert port'):
            prepare(self.registry, subnet, bind, 8443, self.output, 1194)
        self.render()
        self.assertEqual(ingress.read_text(), '')

    def test_preserves_managed_profiles_and_rejects_new_static_address_collision(self):
        self.render()
        managed = self.output / 'ccd' / str(uuid.uuid4())
        managed.write_text('# gva-managed-vpn-site\nifconfig-push 10.253.17.12 255.255.255.0\n')
        self.render()
        self.assertTrue(managed.is_file())
        self.registry['sites'][str(uuid.uuid4())] = '10.253.17.12'
        with self.assertRaisesRegex(ValueError, 'reserved, duplicate or out-of-subnet'):
            self.render()
        self.assertTrue(managed.is_file())

    def test_preserves_disabled_static_profile_when_its_address_is_reused(self):
        self.render()
        disabled = self.output / 'ccd' / self.site
        disabled.write_text('# gva-disabled-static-vpn-site\ndisable\n')
        managed = self.output / 'ccd' / str(uuid.uuid4())
        managed.write_text('# gva-managed-vpn-site\nifconfig-push 10.253.17.10 255.255.255.0\n')
        self.render()
        self.assertEqual(disabled.read_text(), '# gva-disabled-static-vpn-site\ndisable\n')
        self.assertTrue(managed.is_file())

    def test_control_and_keycloak_ports_are_optional_and_distinct(self):
        self.render()
        self.assertEqual((self.output / 'site-ingress').read_text(), '')
        args = (self.registry, ipaddress.IPv4Network('10.253.17.0/24'),
                ipaddress.IPv4Address('192.168.100.20'), 8443, self.output)
        prepare(*args, control_port=30445, issuer_port=30446)
        self.assertEqual((self.output / 'site-ingress').read_text(), '10.253.17.1 10.253.17.0/24 30445 30446\n')
        for ports in ((8443, 30446), (30445, 30445), (30445, None), (0, 30446)):
            with self.assertRaises(ValueError):
                prepare(*args, control_port=ports[0], issuer_port=ports[1])

    def test_rejects_unsafe_site_id_and_duplicate_json_key(self):
        self.registry['sites'] = {'../server.conf': '10.253.17.12'}
        with self.assertRaisesRegex(ValueError, 'canonical 致慧 UUID'):
            self.render()
        self.assertFalse(self.output.exists())
        with self.assertRaisesRegex(ValueError, 'duplicate JSON field'):
            unique_fields([('site', 'first'), ('site', 'second')])


if __name__ == '__main__':
    unittest.main()
