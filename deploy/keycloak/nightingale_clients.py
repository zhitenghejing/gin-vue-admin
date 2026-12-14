"""Validate the same site registrations before Compose and before Keycloak writes."""
import re
from urllib.parse import urlsplit


def lan_clients(entries, console_url, issuer, reserved_ids):
    def origin_key(value):
        parsed = urlsplit(value)
        return parsed.hostname, parsed.port or 443

    origins = {origin_key(console_url), origin_key(issuer)}
    clients = {}
    for name, site in entries:
        if (not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,119}', name)
                or name in reserved_ids or name in clients):
            raise ValueError('夜莺 LAN 客户端 ID 必须有效且独立')
        if not re.fullmatch(r'https://[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+(?::[1-9][0-9]{0,4})?', site):
            raise ValueError('夜莺 LAN 登录需要站点 HTTPS 根地址')
        key = origin_key(site)
        if key in origins:
            raise ValueError('请为每个夜莺 LAN 客户端指定独立的 HTTPS 源地址')
        origins.add(key)
        clients[name] = site
    return clients
