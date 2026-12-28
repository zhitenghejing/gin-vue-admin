#!/usr/bin/env python3
"""Install the company 致慧 stack and connect its shared Keycloak."""
import argparse
import fcntl
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import ssl
import subprocess
import sys
import tempfile
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT.parent / 'keycloak'))
from nightingale_clients import lan_clients

CONSOLE_AUTH_MODE = 'GVA_IDENTITY_CONSOLE_AUTH_MODE'
CONSOLE_AUTH_ACR = 'GVA_IDENTITY_CONSOLE_MFA_ACR'


def required(values, key):
    value = values.get(key, '')
    if not value:
        raise ValueError(f'缺少配置 {key}')
    return value


def load_env(path):
    values = {}
    for number, line in enumerate(path.read_text().splitlines(), 1):
        line = line.strip()
        if not line or line.startswith('#'):
            continue
        key, separator, value = line.partition('=')
        if not separator or not re.fullmatch('[A-Z][A-Z0-9_]*', key) or key in values:
            raise ValueError(f'配置第 {number} 行需要唯一的 KEY=value')
        values[key] = value
    return values


def https(value, *, realm=False):
    u = urlsplit(value)
    if (u.scheme != 'https' or not u.hostname or not re.fullmatch(r'[a-z0-9-]+(?:\.[a-z0-9-]+)+', u.hostname)
            or u.username or u.password or u.query or u.fragment or '%' in value or value.endswith('/')):
        raise ValueError('公共地址必须使用明确的 HTTPS 域名')
    if realm:
        match = re.fullmatch(r'(?:/[a-zA-Z0-9_-]+)*/realms/([A-Za-z0-9_-]+)', u.path)
        if not match or match.group(1) == 'master':
            raise ValueError('KC_ISSUER 必须指向业务 Realm')
    elif u.path:
        raise ValueError('应用 HTTPS 地址必须是源地址，不能包含路径')
    return u


def checked_file(values, key):
    path = Path(required(values, key)).expanduser().resolve()
    if not path.is_file():
        raise ValueError(f'{key} 文件不存在')
    values[key] = str(path)
    return path


def prepare_machine_tls(values):
    prefix = 'GVA_SITE_CONTROL_TLS_'
    fields = ('CERT_FILE', 'KEY_FILE', 'CLIENT_CA_FILE')
    if not any(values.get(prefix + key) for key in ('BIND', *fields)):
        return
    bind = required(values, prefix + 'BIND')
    host, _, port = bind.rpartition(':')
    try:
        ip = ipaddress.IPv4Address(host)
        if ip.is_unspecified or ip.is_multicast or not re.fullmatch('[1-9][0-9]{0,4}', port) or int(port) > 65535:
            raise ValueError
    except ValueError:
        raise ValueError('GVA_SITE_CONTROL_TLS_BIND 需要指定本机 IPv4 地址和端口') from None
    digest = hashlib.sha256()
    for field in fields:
        path = checked_file(values, prefix + field)
        digest.update(hashlib.sha256(path.read_bytes()).digest())
    values['COMPANY_MACHINE_TLS_DIGEST'] = digest.hexdigest()


def private_write(path, value):
    with tempfile.NamedTemporaryFile(mode='w', dir=path.parent, delete=False) as handle:
        temp = Path(handle.name)
        try:
            handle.write(value)
            handle.flush()
            temp.replace(path)
        finally:
            temp.unlink(missing_ok=True)


def login_theme_digest(login, name):
    """Fail early on an incomplete theme and refresh Keycloak's cache when it changes."""
    required_files = ['theme.properties', 'footer.ftl', f'resources/css/{name}.css',
                      f'resources/js/{name}.js', 'resources/scene/scene.css',
                      'resources/img/user.svg', 'resources/img/lock.svg']
    if name == 'nightingale-ops':
        required_files.extend(['resources/css/services.css', 'resources/img/mark.svg'])
    else:
        required_files.append('resources/img/zhiteng-mark.svg')
    required_files.extend(f'resources/scene/rack-{layout}-{mode}.webp'
                          for layout in ('wide', 'portrait', 'mobile') for mode in ('light', 'dark'))
    for relative in required_files:
        path = login / relative
        if not path.is_file() or not path.stat().st_size:
            raise ValueError(f'{name} 登录主题文件缺失或为空 {relative}')
    digest = hashlib.sha256()
    for path in sorted(login.rglob('*')):
        if path.is_file():
            digest.update(path.relative_to(login).as_posix().encode() + b'\0')
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()


def prepare(config):
    values = load_env(config)
    mode = required(values, 'KEYCLOAK_MODE')
    if mode not in ('new', 'existing'):
        raise ValueError('KEYCLOAK_MODE 只能是 new 或 existing')
    gva = https(required(values, 'GVA_PUBLIC_URL'))
    port = gva.port or 443
    values['GVA_HOST'] = gva.hostname
    values['COMPANY_HTTPS_PORT'] = str(port)
    values['COMPANY_BIND_ADDRESS'] = str(ipaddress.IPv4Address(values.get('COMPANY_BIND_ADDRESS', '0.0.0.0')))
    cidrs = [ipaddress.ip_network(c.strip(), strict=False) for c in required(values, 'GVA_ALLOWED_CIDRS').split(',')]
    if any(net.prefixlen == 0 for net in cidrs):
        raise ValueError('致慧内部入口应限制在实际管理网段')
    checked_file(values, 'GVA_TLS_CERT')
    checked_file(values, 'GVA_TLS_KEY')
    prepare_machine_tls(values)
    required(values, 'GVA_INITIAL_ADMIN_USERNAME')
    if mode == 'new':
        themes = ROOT.parent / 'keycloak/themes'
        digests = [login_theme_digest(themes / name / 'login', name)
                   for name in ('gva-console', 'nightingale-ops')]
        values['COMPANY_LOGIN_THEME_DIGEST'] = hashlib.sha256(''.join(digests).encode()).hexdigest()
        auth = https(required(values, 'KC_PUBLIC_URL'))
        if auth.hostname == gva.hostname or (auth.port or 443) != port:
            raise ValueError('同一 HTTPS 网关的认证与致慧须使用不同域名和相同端口')
        realm = values.get('KC_REALM', 'gva')
        if not re.fullmatch('[A-Za-z0-9_-]+', realm) or realm == 'master':
            raise ValueError('KC_REALM 必须是独立业务 Realm')
        values.update(KC_HOST=auth.hostname, KC_ISSUER=f'{auth.geturl()}/realms/{realm}',
                      GVA_IDENTITY_DIRECTORY_BASE_URL=f'http://keycloak:8080/admin/realms/{realm}')
        checked_file(values, 'KC_TLS_CERT')
        checked_file(values, 'KC_TLS_KEY')
        admin_port = int(values.get('KC_ADMIN_LOCAL_PORT', '18081'))
        if not 1 <= admin_port <= 65535 or admin_port == port:
            raise ValueError('Keycloak 回环管理端口无效')
        values['KEYCLOAK_ADMIN_URL'] = f'http://127.0.0.1:{admin_port}'
        values.setdefault('KC_BOOTSTRAP_ADMIN_USERNAME', 'bootstrap-admin')
    else:
        https(required(values, 'KC_ISSUER'), realm=True)
    if values.get('KEYCLOAK_ADMIN_TOKEN_FILE'):
        checked_file(values, 'KEYCLOAK_ADMIN_TOKEN_FILE')
    for key, default in [('GVA_IDENTITY_CLIENT_ID', 'gva-console'),
                         ('GVA_IDENTITY_SERVICE_CLIENT_ID', 'gva-directory')]:
        values.setdefault(key, default)
        if not re.fullmatch(r'[A-Za-z0-9_.-]{1,120}', values[key]):
            raise ValueError(f'{key} 含无效的标识字符')
    nightingale_lan_clients(values)
    state = Path(required(values, 'COMPANY_STATE_DIR')).expanduser().resolve()
    if state.is_relative_to(ROOT.parents[1]):
        raise ValueError('安装状态应存放在源码目录之外')
    values['COMPANY_STATE_DIR'] = str(state)
    if values.get('COMPANY_CA_FILE'):
        checked_file(values, 'COMPANY_CA_FILE')
    name = values.setdefault('COMPANY_PROJECT_NAME', 'gva-company')
    if not re.fullmatch('[a-z0-9][a-z0-9_-]{0,45}', name):
        raise ValueError('COMPANY_PROJECT_NAME 含无效的 Compose 项目名字符')
    return values, state, cidrs


def resolve_install_plan(values, existing):
    if existing is None:
        default_mode = 'password'
    else:
        # The earlier installer only supported MFA and did not record a mode.
        existing = {CONSOLE_AUTH_MODE: 'mfa', **existing}
        default_mode = existing[CONSOLE_AUTH_MODE]
    auth_mode = values.setdefault(CONSOLE_AUTH_MODE, default_mode)
    if auth_mode not in ('password', 'mfa'):
        raise ValueError(f'{CONSOLE_AUTH_MODE} 只能是 password 或 mfa')
    acr = values.setdefault(CONSOLE_AUTH_ACR, (existing or {}).get(CONSOLE_AUTH_ACR, f'company-{auth_mode}'))
    if not re.fullmatch(r'[A-Za-z0-9_.-]{1,120}', acr):
        raise ValueError(f'{CONSOLE_AUTH_ACR} 含无效的标识字符')
    plan = {key: values[key] for key in ('KEYCLOAK_MODE', 'KC_ISSUER', 'GVA_PUBLIC_URL',
                                        'COMPANY_PROJECT_NAME', 'GVA_INITIAL_ADMIN_USERNAME',
                                        'GVA_IDENTITY_CLIENT_ID', 'GVA_IDENTITY_SERVICE_CLIENT_ID',
                                        CONSOLE_AUTH_MODE, CONSOLE_AUTH_ACR)}
    if existing is not None and existing != plan:
        raise ValueError('此安装目录已绑定另一套身份配置，迁移身份需保留原账号映射和 OAuth 客户端')
    return plan


def write_nginx(values, state, cidrs):
    port = values['COMPANY_HTTPS_PORT']
    proxy = f'''
    proxy_set_header Host $http_host;
    proxy_set_header Forwarded "";
    proxy_set_header X-Forwarded-Host $http_host;
    proxy_set_header X-Forwarded-Port {port};
    proxy_set_header X-Forwarded-Proto https;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Prefix "";
    '''
    allow = '\n'.join(f'    allow {network};' for network in cidrs)
    auth_server = ''
    if values['KEYCLOAK_MODE'] == 'new':
        realm = urlsplit(values['KC_ISSUER']).path
        auth_server = f'''
  server {{
    listen {port} ssl;
    server_name {values['KC_HOST']};
    ssl_certificate /run/company-tls/auth.crt;
    ssl_certificate_key /run/company-tls/auth.key;
    set $identity http://keycloak:8080;
    location ^~ {realm}/ {{ proxy_pass $identity; }}
    location ^~ /resources/ {{ proxy_pass $identity; }}
    location ^~ /.well-known/ {{ proxy_pass $identity; }}
    location / {{ return 404; }}
    {proxy}
  }}
'''
    callback = '''location = /oncall123/callback/companyPhone!notice.act {
      limit_except GET { deny all; }
      allow all;
      proxy_pass $gva;
    }'''
    alert_server = ''
    console_callback = callback
    if values.get('GVA_SITE_ALERT_PUBLIC_ORIGIN'):
        alerts = https(values['GVA_SITE_ALERT_PUBLIC_ORIGIN'])
        if str(alerts.port or 443) != port or alerts.hostname == values.get('KC_HOST'):
            raise ValueError('公网报警入口须使用中控 HTTPS 端口，且不能与认证域名相同')
        if alerts.hostname != values['GVA_HOST']:
            console_callback = 'location = /oncall123/callback/companyPhone!notice.act { return 404; }'
            alert_server = f'''
  server {{
    listen {port} ssl;
    server_name {alerts.hostname};
    ssl_certificate /run/company-tls/gva.crt;
    ssl_certificate_key /run/company-tls/gva.key;
    set $gva http://gva:8888;
    {callback}
    location = /api/site-control/alerts/ingest {{
      limit_except POST {{ deny all; }}
      proxy_pass $gva;
    }}
    location / {{ return 404; }}
    {proxy}
  }}
'''
    config = f'''worker_processes auto;
events {{ worker_connections 1024; }}
http {{
  log_format safe '$remote_addr $request_method $uri $status';
  access_log /dev/stdout safe;
  # Nginx request errors include the raw query, which can contain OAuth codes.
  error_log /dev/stderr crit;
  ssl_protocols TLSv1.2 TLSv1.3;
  resolver 127.0.0.11 valid=10s ipv6=off;
  server {{
    listen {port} ssl default_server;
    ssl_reject_handshake on;
    return 404;
  }}
  server {{
    listen {port} ssl;
    server_name {values['GVA_HOST']};
    ssl_certificate /run/company-tls/gva.crt;
    ssl_certificate_key /run/company-tls/gva.key;
{allow}
    deny all;
    set $gva http://gva:8888;
    location ^~ /api/init/ {{ return 404; }}
    {console_callback}
    location = /api/admin/auth/backchannel-logout {{
      limit_except POST {{ deny all; }}
      allow all;
      proxy_pass $gva;
    }}
    location / {{ proxy_pass $gva; }}
    {proxy}
  }}
  {auth_server}
  {alert_server}
}}
'''
    path = state / 'edge/nginx.conf'
    if not path.exists() or path.read_text() != config:
        private_write(path, config)
    digest = hashlib.sha256(config.encode())
    digest.update(Path(values['GVA_TLS_CERT']).read_bytes())
    if values['KEYCLOAK_MODE'] == 'new':
        digest.update(Path(values['KC_TLS_CERT']).read_bytes())
    return digest.hexdigest()


def nightingale_lan_clients(values):
    raw = values.get('NIGHTINGALE_LAN_CLIENTS', '').strip()
    if not raw:
        return {}
    entries = (entry.strip().partition('=')[::2] for entry in raw.split(','))
    return lan_clients(entries, values['GVA_PUBLIC_URL'], values['KC_ISSUER'],
                       (values['GVA_IDENTITY_CLIENT_ID'], values['GVA_IDENTITY_SERVICE_CLIENT_ID']))


def bootstrap_keycloak(values, state, environment):
    path = state / 'keycloak-client.json'
    mode = values['KEYCLOAK_MODE']
    token_file = values.get('KEYCLOAK_ADMIN_TOKEN_FILE')
    sites = nightingale_lan_clients(values)
    if mode == 'new' or token_file or not path.exists():
        cmd = [sys.executable, str(ROOT / 'bootstrap-keycloak.py'), '--mode', mode,
               '--issuer', values['KC_ISSUER'], '--gva-url', values['GVA_PUBLIC_URL'],
               '--admin-username', values['GVA_INITIAL_ADMIN_USERNAME'], '--output', str(path),
               '--client-id', values['GVA_IDENTITY_CLIENT_ID'],
               '--directory-client-id', values['GVA_IDENTITY_SERVICE_CLIENT_ID'],
               '--auth-mode', values[CONSOLE_AUTH_MODE], '--acr', values[CONSOLE_AUTH_ACR]]
        if values.get('KEYCLOAK_ADMIN_URL'):
            cmd += ['--admin-url', values['KEYCLOAK_ADMIN_URL']]
        if token_file:
            cmd += ['--token-file', token_file, '--browser-flow', required(values, 'KEYCLOAK_BROWSER_FLOW')]
        for name, origin in sites.items():
            cmd += ['--nightingale-lan-client', name, origin]
        subprocess.run(cmd, env=environment, check=True)
    elif sites:
        for name, origin in sites.items():
            saved = state / f'nightingale-{name}.json'
            record = json.loads(saved.read_text()) if saved.is_file() else {}
            if (record.get('ClientId') != name or record.get('RedirectURL') != origin + '/callback'
                    or record.get('SsoAddr') != values['KC_ISSUER'] or not record.get('ClientSecret')):
                raise ValueError('为已有 Keycloak 注册夜莺客户端需要 KEYCLOAK_ADMIN_TOKEN_FILE')
    return json.loads(path.read_text())


def install(config, prebuilt=False):
    values, state, cidrs = prepare(config)
    state.mkdir(parents=True, exist_ok=True, mode=0o700)
    # Serializes two installer runs against the same database and credentials.
    with (state / '.install.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        run_install(values, state, cidrs, prebuilt)


def run_install(values, state, cidrs, prebuilt):
    mode = values['KEYCLOAK_MODE']
    if mode == 'existing' and not (state / 'keycloak-client.json').exists():
        required(values, 'KEYCLOAK_ADMIN_TOKEN_FILE')
        required(values, 'KEYCLOAK_BROWSER_FLOW')
    plan_file = state / 'installation.json'
    existing = None
    if plan_file.exists():
        existing = json.loads(plan_file.read_text())
        if not isinstance(existing, dict):
            raise ValueError('现有安装记录无效')
    plan = resolve_install_plan(values, existing)
    for folder in ('edge', 'gva'):
        (state / folder).mkdir(exist_ok=True, mode=0o700)
    private_write(plan_file, json.dumps(plan, indent=2) + '\n')
    secrets_file = state / 'credentials.json'
    credentials = json.loads(secrets_file.read_text()) if secrets_file.exists() else {}
    names = ['GVA_POSTGRES_PASSWORD']
    if mode == 'new':
        names += ['KC_POSTGRES_PASSWORD', 'KC_BOOTSTRAP_ADMIN_PASSWORD', 'GVA_INITIAL_ADMIN_PASSWORD']
    for name in names:
        specified = values.get(name)
        if name in credentials and specified and specified != credentials[name]:
            raise ValueError(f'{name} 已初始化，变更需在对应服务执行密码轮换')
        credentials.setdefault(name, specified or secrets.token_urlsafe(32))
    private_write(secrets_file, json.dumps(credentials, indent=2) + '\n')
    values.update(credentials)
    environment = {**os.environ, **values}
    if values.get('COMPANY_CA_FILE'):
        default_ca = ssl.get_default_verify_paths().cafile
        combined = (Path(default_ca).read_text() + '\n' if default_ca else '') + Path(values['COMPANY_CA_FILE']).read_text()
        private_write(state / 'gva/company-ca.pem', combined)
        environment.update(SSL_CERT_FILE=str(state / 'gva/company-ca.pem'), GVA_CA_BUNDLE_CONTAINER='/app/config/company-ca.pem')
    environment['COMPANY_EDGE_CONFIG_DIGEST'] = write_nginx(values, state, cidrs)
    base = ['docker', 'compose', '--env-file', '/dev/null', '-p', values['COMPANY_PROJECT_NAME'],
            '-f', str(ROOT / 'compose.yaml')]
    if mode == 'new':
        base += ['-f', str(ROOT / 'compose.keycloak.yaml')]
    if values.get('GVA_SITE_CONTROL_TLS_BIND'):
        base += ['-f', str(ROOT / 'compose.sitecontrol.yaml')]

    def compose(*args):
        subprocess.run([*base, *args], env=environment, check=True)

    compose('config', '--quiet')
    if not prebuilt:
        compose('build', 'gva')
    services = ['gva-db', 'edge']
    if mode == 'new':
        services += ['keycloak-db', 'keycloak']
    compose('up', '-d', '--wait', '--wait-timeout', '180', *services)
    client = bootstrap_keycloak(values, state, environment)
    if client.get('consoleAuthMode', 'mfa') != values[CONSOLE_AUTH_MODE] or any(
            client.get(k) != values[v] for k, v in (
                ('issuer', 'KC_ISSUER'), ('clientId', 'GVA_IDENTITY_CLIENT_ID'),
                ('serviceClientId', 'GVA_IDENTITY_SERVICE_CLIENT_ID'), ('consoleMfaAcr', CONSOLE_AUTH_ACR))):
        raise ValueError('Keycloak 客户端初始化结果与安装配置不一致')
    environment.update(GVA_IDENTITY_CLIENT_SECRET=client['clientSecret'],
                       GVA_IDENTITY_SERVICE_CLIENT_SECRET=client['serviceClientSecret'])
    injected = ['GVA_PUBLIC_URL', 'GVA_POSTGRES_PASSWORD', 'KC_ISSUER', 'GVA_IDENTITY_CLIENT_ID',
                'GVA_IDENTITY_CLIENT_SECRET', 'GVA_IDENTITY_SERVICE_CLIENT_ID', 'GVA_IDENTITY_SERVICE_CLIENT_SECRET',
                CONSOLE_AUTH_ACR]
    flags = [arg for key in injected for arg in ('-e', key)]
    cli = ['run', '--rm', '-T', '--no-deps', *flags]
    command = ['--entrypoint', '/app/gva-identity', 'gva']
    compose(*cli, '--volume', str(state / 'gva') + ':/app/install-config:rw', *command,
            '--config', '/app/install-config/config.yaml', '--company-render-config')
    compose(*cli, *command, '--config', '/app/config/config.yaml', '--company-bootstrap',
            '--subject', client['adminSubject'], '--user-id', '1')
    compose('up', '-d', '--no-build', '--wait', '--wait-timeout', '120', 'gva')
    print(f"致慧 {values['GVA_PUBLIC_URL']}")
    print(f"Keycloak issuer {values['KC_ISSUER']}")
    if mode == 'new':
        print(f'新建管理员的临时密码见私有文件 {secrets_file}')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--env-file', type=Path, required=True)
    parser.add_argument('--prebuilt', action='store_true', help='使用 GVA_IMAGE 指定的已有发布镜像')
    args = parser.parse_args()
    try:
        install(args.env_file, args.prebuilt)
    except (ValueError, OSError, KeyError, subprocess.CalledProcessError) as error:
        print(f'公司中控安装失败：{error}', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
