#!/usr/bin/env python3
"""Initialize the company OIDC clients and write credentials to a private file."""

import argparse
import json
import os
from pathlib import Path
import re
import stat
import sys
import tempfile
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "keycloak"))
from customer_policy import BUSINESS_ID_ATTRIBUTE, bootstrap_profile
from nightingale_clients import lan_clients

REALM_OWNER = "gva.company-install.origin"
CLIENT_OWNER = "gva.company-install.origin"
MFA_FLOW = "gva-console-mfa"
PASSWORD_FLOW = "gva-console-password"
DIRECTORY_ROLES = {"query-users", "view-users", "manage-users", "create-client"}
LOA_PROVIDER = "conditional-level-of-authentication"
PASSWORD_PROVIDER = "auth-username-password-form"
SECOND_FACTOR_PROVIDERS = {"auth-otp-form", "webauthn-authenticator", "auth-recovery-code-form"}
SAFE_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\Z")
SAFE_PREFIX = r"(?:/[A-Za-z0-9_-]+)*"


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, new_url):
        return None


class APIError(ValueError):
    def __init__(self, method, path, status):
        super().__init__(f"Keycloak {method} {path.split('?', 1)[0]} returned HTTP {status}")
        self.status = status


class Keycloak:
    def __init__(self, base, realm, token=None):
        self.base = base
        self.realm_path = "/admin/realms/" + quote(realm, safe="")
        self.token = token
        self.opener = build_opener(NoRedirect())

    def request(self, path, method="GET", data=None, expected=200, form=False):
        headers = {}
        body = None
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if data is not None:
            headers["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
            body = (urlencode(data) if form else json.dumps(data)).encode()
        request = Request(self.base + path, body, headers, method=method)
        try:
            response = self.opener.open(request, timeout=15)
        except HTTPError as error:
            with error:
                raise APIError(method, path, error.code) from None
        except URLError:
            raise ValueError("无法访问 Keycloak 管理地址，请核对 HTTPS 证书和网络") from None
        with response:
            if response.status != expected:
                raise APIError(method, path, response.status)
            return json.load(response) if expected == 200 else None

    def handle(self, path="", method="GET", data=None, expected=200):
        return self.request(self.realm_path + path, method, data, expected)

    def master_login(self):
        username = os.environ.get("KC_BOOTSTRAP_ADMIN_USERNAME")
        password = os.environ.get("KC_BOOTSTRAP_ADMIN_PASSWORD")
        if not username or not password:
            raise ValueError("新安装需要 Keycloak 引导管理员凭据，已有实例使用 --token-file")
        token = self.request(
            "/realms/master/protocol/openid-connect/token", "POST",
            {"grant_type": "password", "client_id": "admin-cli", "username": username, "password": password},
            form=True,
        )
        self.token = token.get("access_token")
        if not self.token:
            raise ValueError("无法取得 Keycloak 引导管理员令牌")

    def named(self, entity, attr, value):
        query = {attr: value, "max": 2}
        if entity == "users":
            query["exact"] = "true"
        matches = [
            item for item in self.handle(f"/{entity}?{urlencode(query)}")
            if item.get(attr) == value
        ]
        if len(matches) > 1:
            raise ValueError(f"Keycloak {entity} 中存在多个同名对象")
        return matches[0] if matches else None


def trusted_base(value, *, allow_loopback=False, allow_prefix=False):
    parts = urlsplit(value)
    if (parts.scheme != "https" and not (allow_loopback and parts.scheme == "http"
            and parts.hostname in ("127.0.0.1", "::1"))
            or not parts.hostname or parts.username is not None
            or parts.query or parts.fragment or re.search(r"[\s\\]", value)):
        raise ValueError("需要有效的 HTTPS 地址，管理地址可显式使用回环 HTTP")
    if parts.port == 0:
        raise ValueError("地址端口无效")
    path = parts.path.rstrip("/")
    if not re.fullmatch(SAFE_PREFIX if allow_prefix else "", path):
        raise ValueError("地址包含不支持的路径")
    return f"{parts.scheme}://{parts.netloc}{path}"


def parse_issuer(value):
    parts = urlsplit(value)
    match = re.fullmatch(f"({SAFE_PREFIX})/realms/([A-Za-z0-9][A-Za-z0-9_.-]{{0,127}})", parts.path)
    if not match or match[2] == "master" or parts.query or parts.fragment:
        raise ValueError("issuer 必须为 https://<Keycloak 主机>/realms/<业务 Realm>")
    base = trusted_base(f"{parts.scheme}://{parts.netloc}{match[1]}", allow_prefix=True)
    if value != f"{base}/realms/{match[2]}":
        raise ValueError("issuer 必须与标准 HTTPS 地址一致")
    return base, match[2]


def level_config(level):
    return {"alias": f"gva-console-loa-{level}",
            "config": {"loa-condition-level": str(level), "loa-max-age": "1800"}}


def flow_definition(auth_mode="mfa"):
    alias = PASSWORD_FLOW if auth_mode == "password" else MFA_FLOW
    forms = alias + " forms"
    password = alias + " password"
    otp = alias + " otp"

    def link(alias, requirement, priority):
        return {"flowAlias": alias, "authenticatorFlow": True, "requirement": requirement,
                "priority": priority, "userSetupAllowed": False}

    def execution(authenticator, requirement, priority, **kwargs):
        return {"authenticator": authenticator, "authenticatorFlow": False, "requirement": requirement,
                "priority": priority, "userSetupAllowed": False, **kwargs}

    def flow(alias, top_level, executions):
        return {"alias": alias, "providerId": "basic-flow", "topLevel": top_level,
                "builtIn": False, "authenticationExecutions": executions}

    steps = [link(password, "CONDITIONAL", 10)]
    if auth_mode == "mfa":
        steps.append(link(otp, "CONDITIONAL", 20))
    flows = [
        flow(alias, True, [execution("auth-cookie", "ALTERNATIVE", 10),
                           link(forms, "ALTERNATIVE", 20)]),
        flow(forms, False, steps),
        flow(password, False, [
            execution(LOA_PROVIDER, "REQUIRED", 10, authenticatorConfig=level_config(1)["alias"]),
            execution(PASSWORD_PROVIDER, "REQUIRED", 20),
        ]),
    ]
    if auth_mode == "mfa":
        flows.append(flow(otp, False, [
            execution(LOA_PROVIDER, "REQUIRED", 10, authenticatorConfig=level_config(2)["alias"]),
            execution("auth-otp-form", "REQUIRED", 20),
        ]))
    return flows


def ensure_realm(kc, realm, origin, acr, mode, auth_mode="mfa"):
    try:
        current = kc.handle()
    except APIError as error:
        if error.status != 404 or mode != "new":
            raise
        attributes = {REALM_OWNER: origin}
        levels = [level_config(1)]
        if auth_mode == "mfa":
            attributes["acr.loa.map"] = json.dumps({acr: 2})
            levels.append(level_config(2))
        kc.request("/admin/realms", "POST", {
            "realm": realm, "enabled": True, "sslRequired": "external",
            "registrationAllowed": False, "registrationEmailAsUsername": False,
            "loginWithEmailAllowed": False, "resetPasswordAllowed": False,
            "verifyEmail": False, "bruteForceProtected": True,
            "accessTokenLifespan": 300, "ssoSessionIdleTimeout": 1800, "ssoSessionMaxLifespan": 28800,
            "attributes": attributes, "authenticatorConfig": levels,
            "authenticationFlows": flow_definition(auth_mode),
            "components": {"org.keycloak.userprofile.UserProfileProvider": [{
                "name": "declarative-user-profile", "providerId": "declarative-user-profile",
                "config": {"kc.user.profile.config": [json.dumps(bootstrap_profile())]},
            }]},
        }, expected=201)
        current = kc.handle()
    attributes = current.get("attributes", {})
    if mode == "new" and attributes.get(REALM_OWNER) != origin:
        raise ValueError("已有 Realm 不属于当前公司安装，请使用 existing 模式接入")
    if auth_mode == "password":
        return 1
    levels = json.loads(attributes.get("acr.loa.map", "{}"))
    required_level = levels.get(acr)
    if type(required_level) is not int or required_level < 2:
        raise ValueError("配置的 ACR 必须在 Realm 中映射到至少 LoA 2")
    return required_level


def validate_password_flow(kc, rows):
    active = []
    disabled_depth = None
    for row in rows:
        level = row["level"]
        if disabled_depth is not None and level > disabled_depth:
            continue
        disabled_depth = None
        if row["requirement"] == "DISABLED":
            disabled_depth = level
            continue
        active.append(row)
    # Match the password flow's entire enabled structure. A password step by
    # itself does not rule out a parallel path or an extra authentication step.
    structure = [(row["level"], row.get("providerId"), row["requirement"]) for row in active]
    if structure != [
        (0, "auth-cookie", "ALTERNATIVE"),
        (0, None, "ALTERNATIVE"),
        (1, None, "CONDITIONAL"),
        (2, LOA_PROVIDER, "REQUIRED"),
        (2, PASSWORD_PROVIDER, "REQUIRED"),
    ] or not all(active[i].get("authenticationFlow") for i in (1, 2)):
        raise ValueError("密码模式需要专用浏览器流程，使用必需的用户名密码和 LoA 1，不启用其他验证步骤")
    condition = active[3].get("authenticationConfig")
    if not condition:
        raise ValueError("密码浏览器流程缺少 LoA 1 条件配置")
    config = kc.handle("/authentication/config/" + quote(condition, safe=""))
    if str(config["config"].get("loa-condition-level")) != "1":
        raise ValueError("密码浏览器流程的认证等级必须为 LoA 1")


def effective_flow(kc, alias, required_level, auth_mode="mfa"):
    flows = [
        flow for flow in kc.handle("/authentication/flows")
        if flow.get("alias") == alias and flow.get("topLevel")
    ]
    if len(flows) != 1:
        raise ValueError("未找到指定的顶层 Keycloak 浏览器流程")
    rows = kc.handle("/authentication/flows/" + quote(alias, safe="") + "/executions")
    if auth_mode == "password":
        validate_password_flow(kc, rows)
        return flows[0]["id"]
    stack = []
    conditions = {}
    factors = set()
    for row in rows:
        depth = row["level"]
        stack = stack[:depth]
        if row["requirement"] == "DISABLED" or any(not item for item in stack):
            stack.append(None)
            continue
        ancestors = tuple(item["id"] for item in stack)
        provider = row.get("providerId")
        if provider == LOA_PROVIDER and row["requirement"] == "REQUIRED" and row.get("authenticationConfig"):
            cfg = kc.handle("/authentication/config/" + quote(row["authenticationConfig"], safe=""))
            level = int(cfg["config"]["loa-condition-level"])
            if level >= required_level:
                if not stack or stack[-1]["requirement"] != "CONDITIONAL":
                    raise ValueError("高等级 LoA 执行项需要位于条件子流程")
                conditions[ancestors] = level
        elif provider in SECOND_FACTOR_PROVIDERS and row["requirement"] == "REQUIRED":
            factors.add(ancestors)
        stack.append(row)
    if not conditions or conditions.keys() - factors:
        raise ValueError("请提供为所选 ACR 配置了必需 OTP 或 WebAuthn 的浏览器流程")
    return flows[0]["id"]


def ensure_client(kc, client_id, origin, attributes, **configuration):
    current = kc.named("clients", "clientId", client_id)
    desired = {
        "clientId": client_id, "protocol": "openid-connect", "enabled": True,
        "publicClient": False, "bearerOnly": False, "directAccessGrantsEnabled": False,
        "implicitFlowEnabled": False, "clientAuthenticatorType": "client-secret",
        "attributes": {CLIENT_OWNER: origin, **attributes}, **configuration,
    }
    if current is None:
        kc.handle("/clients", "POST", desired, expected=201)
        current = kc.named("clients", "clientId", client_id)
    if current is None:
        raise ValueError("未能读取新建的 Keycloak 客户端")
    if current.get("attributes", {}).get(CLIENT_OWNER) != origin:
        raise ValueError("指定的 Keycloak 客户端名称已被其他安装占用，请选用新客户端 ID")
    for key, expected in desired.items():
        actual = current.get(key)
        if key == "attributes":
            actual = {name: (actual or {}).get(name) for name in expected}
        if isinstance(expected, list):
            actual, expected = sorted(actual or []), sorted(expected)
        if actual != expected:
            raise ValueError(f"已管理的 Keycloak 客户端配置发生变化，请核对字段 {key}")
    return current["id"]


def ensure_acr_scope(kc, client_id):
    scope = next((item for item in kc.handle("/client-scopes") if item["name"] == "acr"), None)
    if scope is None or not any(mapper.get("protocolMapper") == "oidc-acr-mapper"
            and mapper.get("config", {}).get("id.token.claim") == "true"
            for mapper in scope.get("protocolMappers", [])):
        raise ValueError("Keycloak Realm 需要在 acr 客户端范围中启用 ID Token 的 ACR 映射")
    path = "/clients/" + quote(client_id, safe="") + "/default-client-scopes"
    if not any(item["id"] == scope["id"] for item in kc.handle(path)):
        kc.handle(path + "/" + quote(scope["id"], safe=""), "PUT", expected=204)


def ensure_directory_permissions(kc, directory_id):
    realm_management = kc.named("clients", "clientId", "realm-management")
    if realm_management is None:
        raise ValueError("Keycloak Realm 缺少 realm-management 客户端")
    management_path = "/clients/" + quote(realm_management["id"], safe="")
    directory_path = "/clients/" + quote(directory_id, safe="")
    user = kc.handle(directory_path + "/service-account-user")
    suffix = "/clients/" + quote(realm_management["id"], safe="")
    for prefix in ("/users/" + quote(user["id"], safe="") + "/role-mappings", directory_path + "/scope-mappings"):
        assigned = kc.handle(prefix + suffix)
        names = {role["name"] for role in assigned}
        if names - DIRECTORY_ROLES:
            raise ValueError("目录客户端已有超出预期的 Realm 管理角色，请核对后再接入")
        missing = DIRECTORY_ROLES - names
        if missing:
            roles = [kc.handle(management_path + "/roles/" + name) for name in sorted(missing)]
            kc.handle(prefix + suffix, "POST", roles, expected=204)


def ensure_admin(kc, username, mode):
    user = kc.named("users", "username", username)
    if user is None and mode == "new":
        password = os.environ.get("GVA_INITIAL_ADMIN_PASSWORD")
        if not password or len(password) < 16:
            raise ValueError("新管理员的临时密码须通过 GVA_INITIAL_ADMIN_PASSWORD 提供，至少 16 位")
        kc.handle("/users", "POST", {
            "username": username, "enabled": True, "firstName": "致慧", "lastName": "管理员",
            "requiredActions": ["UPDATE_PASSWORD"],
            "credentials": [{"type": "password", "value": password, "temporary": True}],
        }, expected=201)
        user = kc.named("users", "username", username)
    if user is None or not user.get("enabled"):
        raise ValueError("首个致慧管理员必须是已启用的 Keycloak 账号")
    if BUSINESS_ID_ATTRIBUTE in user.get("attributes", {}):
        raise ValueError("客户员工身份不能绑定为公司管理员")
    return user["id"]


def private_file(path, data):
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as stream:
            temporary = Path(stream.name)
            json.dump(data, stream, indent=2)
            stream.write("\n")
        os.replace(temporary, path)
    finally:
        if temporary is not None and temporary.exists():
            temporary.unlink()


def configure(args):
    provider, realm = parse_issuer(args.issuer)
    origin = trusted_base(args.gva_url)
    base = trusted_base(args.admin_url or provider, allow_loopback=True, allow_prefix=True)
    kc = Keycloak(base, realm)
    for name in (args.client_id, args.directory_client_id, args.admin_username, args.acr):
        if not SAFE_NAME.fullmatch(name):
            raise ValueError("客户端 ID、用户名和 ACR 必须使用有效标识")
    if args.client_id == args.directory_client_id:
        raise ValueError("登录客户端与目录客户端必须使用不同 ID")
    site_clients = lan_clients(args.nightingale_lan_client, origin, args.issuer,
                               (args.client_id, args.directory_client_id))
    if args.token_file:
        if not stat.S_ISREG(args.token_file.stat().st_mode) or args.token_file.stat().st_mode & 0o077:
            raise ValueError("Keycloak 管理令牌文件须为仅所有者可访问的普通文件")
        kc.token = args.token_file.read_text().strip()
        if not re.fullmatch(r"[A-Za-z0-9._-]+", kc.token):
            raise ValueError("Keycloak 管理令牌文件无效")
    elif args.mode == "new":
        kc.master_login()
    else:
        raise ValueError("接入已有 Keycloak 需要 --token-file")
    if args.mode == "existing" and not args.browser_flow:
        raise ValueError("接入已有 Keycloak 需要 --browser-flow 指定对应认证模式的浏览器流程")
    default_flow = PASSWORD_FLOW if args.auth_mode == "password" else MFA_FLOW
    required_level = ensure_realm(kc, realm, origin, args.acr, args.mode, args.auth_mode)
    flow_id = effective_flow(kc, args.browser_flow or default_flow, required_level, args.auth_mode)
    admin = ensure_admin(kc, args.admin_username, args.mode)
    attributes = {
        "pkce.code.challenge.method": "S256", "login_theme": "gva-console",
        "post.logout.redirect.uris": origin + "/",
        "backchannel.logout.url": origin + "/api/admin/auth/backchannel-logout",
        "backchannel.logout.session.required": "true",
        "backchannel.logout.revoke.offline.tokens": "true",
        "default.acr.values": args.acr, "minimum.acr.value": args.acr,
    }
    if args.auth_mode == "password":
        attributes["acr.loa.map"] = json.dumps({args.acr: required_level})
    browser_id = ensure_client(kc, args.client_id, origin, attributes,
        standardFlowEnabled=True, serviceAccountsEnabled=False,
        redirectUris=[origin + "/api/admin/auth/callback"], webOrigins=[origin],
        authenticationFlowBindingOverrides={"browser": flow_id})
    if args.auth_mode == "password":
        ensure_acr_scope(kc, browser_id)
    directory_id = ensure_client(kc, args.directory_client_id, origin, {},
        standardFlowEnabled=False, serviceAccountsEnabled=True, fullScopeAllowed=False,
        defaultClientScopes=["roles", "profile", "email", "kc-admin-api", "service_account"],
        optionalClientScopes=[])
    ensure_directory_permissions(kc, directory_id)
    for name, site in site_clients.items():
        callback = site + "/callback"
        lan_id = ensure_client(kc, name, origin, {
            "login_theme": "nightingale-ops", "pkce.code.challenge.method": "S256",
        }, standardFlowEnabled=True, serviceAccountsEnabled=False, fullScopeAllowed=False,
            baseUrl=site, redirectUris=[callback], webOrigins=[site])
        private_file(args.output.parent / f"nightingale-{name}.json", {
            "SsoAddr": args.issuer, "ClientId": name, "RedirectURL": callback,
            "ClientSecret": kc.handle("/clients/" + quote(lan_id, safe="") + "/client-secret")["value"],
        })
    private_file(args.output, {
        "issuer": args.issuer, "clientId": args.client_id,
        "clientSecret": kc.handle("/clients/" + quote(browser_id, safe="") + "/client-secret")["value"],
        "serviceClientId": args.directory_client_id,
        "serviceClientSecret": kc.handle("/clients/" + quote(directory_id, safe="") + "/client-secret")["value"],
        "adminSubject": admin, "consoleMfaAcr": args.acr, "consoleAuthMode": args.auth_mode,
    })
    print("Keycloak 客户端及首个管理员已就绪，凭据已写入私有文件。")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("new", "existing"), required=True)
    parser.add_argument("--issuer", required=True)
    parser.add_argument("--gva-url", required=True)
    parser.add_argument("--admin-url")
    parser.add_argument("--token-file", type=Path)
    parser.add_argument("--admin-username", required=True)
    parser.add_argument("--client-id", default="gva-console")
    parser.add_argument("--directory-client-id", default="gva-directory")
    parser.add_argument("--nightingale-lan-client", action="append", nargs=2, default=[],
                        metavar=("CLIENT_ID", "HTTPS_ORIGIN"))
    parser.add_argument("--auth-mode", choices=("password", "mfa"), default="mfa")
    parser.add_argument("--acr")
    parser.add_argument("--browser-flow")
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    if args.acr is None:
        args.acr = "company-password" if args.auth_mode == "password" else "company-mfa"
    try:
        configure(args)
    except (KeyError, TypeError, ValueError, OSError) as error:
        # APIError and validation messages never include response bodies or secrets.
        print(f"Keycloak 初始化失败：{error}", file=sys.stderr)
        raise SystemExit(1)


if __name__ == "__main__":
    main()
