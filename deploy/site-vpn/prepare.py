#!/usr/bin/env python3
"""Render the company OpenVPN configuration from the trusted 致慧 VPN registry."""

import argparse
import fcntl
import ipaddress
import json
import os
from pathlib import Path
import tempfile
import uuid


HUB_DIR = '/etc/openvpn/site-hub'
MANAGED_CCD_HEADER = '# gva-managed-vpn-site'
DISABLED_STATIC_CCD_HEADER = '# gva-disabled-static-vpn-site'
PRIVATE_NETWORKS = tuple(ipaddress.IPv4Network(value) for value in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16'))


def unique_fields(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError('duplicate JSON field in VPN registry')
        result[key] = value
    return result


def valid_site_id(value):
    try:
        return str(uuid.UUID(value)) == value
    except (AttributeError, ValueError):
        return False


def site_addresses(registry, subnet, server_ip):
    sites = registry.get('sites')
    if not isinstance(sites, dict):
        raise ValueError('sites must map 致慧 site IDs to addresses')
    result = {}
    used = {subnet.network_address, subnet.broadcast_address, server_ip}
    for site_id, value in sites.items():
        if not valid_site_id(site_id) or not isinstance(value, str):
            raise ValueError('each site must have its canonical 致慧 UUID and an IPv4 address')
        ip = ipaddress.IPv4Address(value)
        if ip not in subnet or ip in used:
            raise ValueError(f'site {site_id} has a reserved, duplicate or out-of-subnet address')
        used.add(ip)
        result[site_id] = ip
    return result


def atomic_write(path, content):
    # A live OpenVPN instance may read its CCD on a client connection while the
    # operator is updating the registry. Never leave a partially written profile.
    descriptor, temporary = tempfile.mkstemp(dir=path.parent)
    try:
        with os.fdopen(descriptor, 'w', encoding='utf-8') as stream:
            stream.write(content)
        os.replace(temporary, path)
    finally:
        Path(temporary).unlink(missing_ok=True)


def prepare(registry, subnet, bind, site_port, output, alert_port=None, control_port=None, issuer_port=None):
    protocol = {'udp': 'udp4', 'tcp': 'tcp4-server'}.get(registry.get('protocol'))
    vpn_port = registry.get('remotePort')
    if not protocol or type(vpn_port) is not int or not 1 <= vpn_port <= 65535:
        raise ValueError('protocol must be udp or tcp and remotePort must be a valid port')
    if not 1 <= site_port <= 65535 or vpn_port == site_port and protocol != 'udp4':
        raise ValueError('choose a valid site port distinct from the TCP VPN port')
    if alert_port is not None and (not 1 <= alert_port <= 65535 or alert_port == site_port
                                   or (alert_port == vpn_port and protocol != 'udp4')):
        raise ValueError('choose a valid alert port distinct from the site and TCP VPN ports')
    if control_port is not None or issuer_port is not None:
        ports = (control_port, issuer_port)
        reserved = {site_port, alert_port}
        if protocol != 'udp4':
            reserved.add(vpn_port)
        if (any(type(port) is not int or not 1 <= port <= 65535 or port in reserved for port in ports)
                or control_port == issuer_port):
            raise ValueError('choose two distinct control and issuer ports for site connections')
    if not 16 <= subnet.prefixlen <= 29 or not any(subnet.subnet_of(network) for network in PRIVATE_NETWORKS):
        raise ValueError('use a dedicated RFC 1918 subnet with prefix length between 16 and 29')
    server_ip = subnet.network_address + 1
    addresses = site_addresses(registry, subnet, server_ip)
    tls_crypt = registry.get('tlsCryptKeyFile')
    if tls_crypt is not None and not isinstance(tls_crypt, str):
        raise ValueError('tlsCryptKeyFile must be a string')

    directives = [
        f'local {bind}', f'port {vpn_port}', f'proto {protocol}',
        'dev tun-gva-site', 'dev-type tun', 'disable-dco', 'topology subnet',
        f'server {subnet.network_address} {subnet.netmask} nopool',
        f'client-config-dir {HUB_DIR}/ccd', 'ccd-exclusive',
        f'ca {HUB_DIR}/ca.crt', f'cert {HUB_DIR}/server.crt', f'key {HUB_DIR}/server.key',
        f'crl-verify {HUB_DIR}/crl.pem', 'dh none', 'tls-version-min 1.2',
        'verify-client-cert require', 'remote-cert-tls client',
        'keepalive 10 60', 'persist-key', 'persist-tun',
        'tmp-dir /run', 'status /run/openvpn-status.log 10', 'status-version 3', 'verb 3',
    ]
    if tls_crypt:
        directives.append(f'tls-crypt {HUB_DIR}/tls-crypt.key')

    output.mkdir(mode=0o700, parents=True, exist_ok=True)
    descriptor = os.open(output / '.prepare.lock', os.O_CLOEXEC | os.O_CREAT | os.O_NOFOLLOW | os.O_RDWR, 0o600)
    with os.fdopen(descriptor, 'w') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        ccd = output / 'ccd'
        if ccd.is_symlink():
            raise ValueError('the CCD directory must be owned by this deployment')
        ccd.mkdir(mode=0o700, exist_ok=True)
        old_profiles = []
        managed_addresses = {}
        disabled_sites = set()
        for path in ccd.iterdir():
            if path.is_symlink() or not path.is_file():
                raise ValueError('CCD directory must contain only previously generated site profiles')
            if path.name.startswith('.gva-managed-ccd-'):
                continue
            if not valid_site_id(path.name):
                raise ValueError('CCD directory must contain only previously generated site profiles')
            with path.open(encoding='utf-8') as profile:
                header = profile.readline().rstrip('\n')
                if header == DISABLED_STATIC_CCD_HEADER:
                    if profile.read() != 'disable\n':
                        raise ValueError('disabled static CCD profile has unexpected content')
                    disabled_sites.add(path.name)
                    continue
                if header == MANAGED_CCD_HEADER:
                    directive, address, mask = profile.readline().split()
                    if directive != 'ifconfig-push' or mask != str(subnet.netmask) or profile.read():
                        raise ValueError('managed CCD profile requires the existing subnet and a single address assignment')
                    managed_addresses[path.name] = address
                    continue
            old_profiles.append(path)
        addresses = {site_id: ip for site_id, ip in addresses.items() if site_id not in disabled_sites}
        if managed_addresses.keys() & addresses.keys():
            raise ValueError('the VPN registry cannot overwrite a site managed by GVA')
        if managed_addresses:
            active_static = {site_id: str(ip) for site_id, ip in addresses.items()}
            site_addresses({'sites': {**active_static, **managed_addresses}}, subnet, server_ip)
        for site_id, ip in addresses.items():
            atomic_write(ccd / site_id, f'ifconfig-push {ip} {subnet.netmask}\n')
        for path in old_profiles:
            if path.name not in addresses:
                path.unlink()
        atomic_write(output / 'site-port', f'{site_port}\n')
        atomic_write(output / 'alert-ingress', f'{server_ip} {subnet} {alert_port}\n' if alert_port is not None else '')
        atomic_write(output / 'site-ingress',
                     f'{server_ip} {subnet} {control_port} {issuer_port}\n' if control_port is not None else '')
        atomic_write(output / 'server.conf', '\n'.join(directives) + '\n')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', required=True, type=Path, help='trusted 致慧 VPN registry JSON')
    parser.add_argument('--output', required=True, type=Path, help='dedicated private company hub directory')
    parser.add_argument('--subnet', required=True, type=ipaddress.IPv4Network, help='dedicated tunnel IPv4 subnet')
    parser.add_argument('--bind', default='0.0.0.0', type=ipaddress.IPv4Address, help='company host IPv4 bind address')
    parser.add_argument('--site-port', default=8443, type=int, help='tunnel-side Nightingale TCP port')
    parser.add_argument('--alert-port', type=int, help='enable a TCP port on the hub tunnel address for GVA alert ingestion')
    parser.add_argument('--control-port', type=int, help='machine mTLS port on the OpenVPN server')
    parser.add_argument('--issuer-port', type=int, help='fixed Keycloak TLS port on the OpenVPN server')
    args = parser.parse_args()
    try:
        with args.config.open(encoding='utf-8') as stream:
            registry = json.load(stream, object_pairs_hook=unique_fields)
        if not isinstance(registry, dict):
            raise ValueError('VPN registry must be a JSON object')
        prepare(registry, args.subnet, args.bind, args.site_port, args.output, args.alert_port,
                args.control_port, args.issuer_port)
    except (OSError, ValueError, TypeError) as exc:
        parser.exit(1, f'{exc}\n')


if __name__ == '__main__':
    main()
