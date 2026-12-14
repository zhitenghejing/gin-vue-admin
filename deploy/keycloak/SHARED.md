# 跨 preview 共享 Keycloak

共享认证入口为 <https://gva-auth.zhiteng.win>，issuer 为 `https://gva-auth.zhiteng.win/realms/gva-local`。管理台 <https://gva-auth.zhiteng.win/admin/> 使用 `bootstrap-admin`，平台既有测试管理员为 `dev-admin`。既有 `test_user01` 等用户保留在同一个 realm，密码以 Keycloak 当前设置为准。

当前 identity worktree 的预览入口为 <https://gva-dev2.zhiteng.win>，LAN 网关为 `http://192.168.0.152:30411`。启用统一身份后，访问致慧会自动启动登录。使用 LAN 地址的预览会先切换到配置的登录 origin，再创建浏览器事务 Cookie，OAuth 回调、刷新 Cookie 和退出返回都使用该 origin。地址有效期取决于服务持续运行，以 `make preview-status` 的实际结果为准。另一 worktree 的 `gva-dev1` 和端口 30410 独立保留。

## 生命周期与数据

| 资源 | 所有者与位置 | preview stop/destroy 的影响 |
| --- | --- | --- |
| Keycloak 进程和账号库 | `~/.local/state/gva-keycloak/compose.yaml`；外部 Docker 卷 `gva-identity-local_keycloak-data` | 无影响 |
| 认证 HTTPS 隧道 | 持久用户服务 `gva-shared-auth-tunnel.service`，配置在共享目录 | 无影响；不引用 worktree |
| 每个 preview 的 OIDC Client | `gva-preview-<实例目录摘要>`，精确回调、退出地址及 S256 PKCE | 停止不删除；销毁后可在管理台单独清理这个 Client |
| 平台 SQLite、身份映射和业务权限 | 各自 `~/.local/state/gva-preview/<worktree 摘要>/` | 只清理当前 preview |
| 平台签名密钥和令牌加密密钥 | 各实例私有配置，分别随机生成 | 不跨 preview 共享 |

同一 Keycloak 用户可在不同 preview 登录。每个 preview 首次登录分别建立 `issuer + sub` 映射和最小权限角色 999001；菜单、业务角色和业务 ID 不跨库同步。首个管理员通过 CLI 显式绑定本地 ID 1，普通账号不按姓名或邮箱合并。共享身份的密码、启停及 Keycloak SSO 退出影响其关联环境，这是集中账号的预期行为。

当前继续使用已有 26.8.2 `start-dev` 与 H2，供开发预览使用；迁移没有新建账号库。正式生产数据库及高可用切换不在本次范围。共享目录和凭据为 0700/0600，不提交 Git；管理操作只从私有凭据文件读取密钥。

## 从原本地实例迁入

先创建独立认证 Tunnel 并路由 `gva-auth.zhiteng.win`，再执行一次：

```bash
python3 -B deploy/keycloak/shared.py \
  --hostname gva-auth.zhiteng.win \
  --tunnel-id AUTH_TUNNEL_UUID \
  --tunnel-credentials "$HOME/.cloudflared/AUTH_TUNNEL_UUID.json" \
  --adopt-container gva-identity-local-keycloak-1 \
  --credentials-from deploy/keycloak/.local/credentials.json
```

脚本验证镜像与数据卷，停止原容器、离线复制数据到共享目录 `backup-<UTC>/data`，关闭旧容器自动重启，然后用 external volume 启动独立 Compose。原容器和备份保留，失败时可检查共享日志后恢复，不要同时运行两个 H2 实例。既有 realm 不重新导入。脚本拒绝覆盖已配置的共享服务。

日常运维不依赖原 worktree：

```bash
docker compose -f "$HOME/.local/state/gva-keycloak/compose.yaml" ps
docker compose -f "$HOME/.local/state/gva-keycloak/compose.yaml" up -d
systemctl --user status gva-shared-auth-tunnel.service
```

迁移后旧的 18081 `/keycloak` issuer 已被替换。旧平台若继续运行，需更新其 Client、配置并通过 `--previous-issuer` 迁移身份；新 SQLite preview 直接使用共享 issuer。不要再启动旧本地 Keycloak Compose。

## 客户员工直接开户

新 Realm 默认关闭邮箱验证，邮箱为选填资料。客户员工使用临时密码，在首次登录时通过 Keycloak 改密。`gva_business_user_id` 由目录服务写入，用于核对同一开户申请的重试，普通用户无法更改此字段。

既有共享 Realm 使用原数据卷，需显式检查和应用对应设置。准备目标 Realm 的短期管理员令牌，按私有权限存放在文件中。检查需要读取 Realm 和用户配置的权限，应用还需要管理这些配置的权限。

```bash
python3 -B deploy/keycloak/customer_policy.py --issuer "$KEYCLOAK_ISSUER" --token-file "$KEYCLOAK_ADMIN_TOKEN_FILE"
python3 -B deploy/keycloak/customer_policy.py --issuer "$KEYCLOAK_ISSUER" --token-file "$KEYCLOAK_ADMIN_TOKEN_FILE" --apply
```

命令返回 `ready: true` 表示配置已符合要求。带 `--apply` 的命令关闭 `Verify email` 及默认邮箱必做操作，将用户资料中的邮箱改为选填，并配置开户申请标识的管理员权限。MFA 及其他认证流程沿用 Realm 当前配置。历史账号已显式挂载邮箱必做操作时，在管理台核对后按人处理。正式启用前，用未填邮箱的测试账号通过对应夜莺站点完成首次改密。

<a id="gva-预览登录主题"></a>

## 致慧预览登录主题

共享预览的致慧登录页默认使用 `gva-console` 机柜主题。`shared.py` 把 `gva-console` 和 `nightingale-ops` 复制到共享状态目录，`compose.shared.yaml` 分别只读挂载到 `/opt/keycloak/themes/` 下的同名目录。主题随共享服务保留，归档或销毁某个工作树不会删除它们。两者由各自的客户端选择，保留 Realm 及其他客户端原有的主题设置。

升级仅在容器内复制过主题的旧服务时，先备份当前主题、Compose 配置和账号库，再把主题放到共享状态目录的 `themes/` 下。核对共享 Compose 的数据卷和环境配置，补齐与 `compose.shared.yaml` 相同的只读挂载，然后重建 Keycloak 容器。保持原有外部卷，已有 Realm 无需重新导入。

更新已挂载的致慧主题时，将 `deploy/keycloak/themes/gva-console/` 的内容同步到 `~/.local/state/gva-keycloak/themes/gva-console/`。单独执行 `make preview-refresh` 只刷新当前工作树的应用。验收时从实际预览地址进入登录页，确认浏览器加载 `gva-console/scene/scene.css` 及对应机柜图，再运行 `make preview-check` 验证登录流程。

本地登录和统一登录独立打包。修改 `web/src/assets/login/` 后同步到 `gva-console/login/resources/scene/`。更新 `theme.properties` 中自定义 CSS 和 JS 的 `v` 参数，取文件 SHA-256 的前 12 位，以便浏览器获取新版本。`make verify` 检查两套资源和版本号。

`preview_identity.py` 为新建预览客户端默认设置 `login_theme=gva-console`。重新配置时，已有的客户端主题设置优先。Keycloak 管理台的对应入口为致慧预览客户端的「登录设置 → Login theme」。

## 新 preview 接入

先按最新工作流安装依赖、初始化隔离 preview，配置它自己的固定域名和隧道；不能复用另一个 preview 的 Client 或回调域名：

Keycloak 配置工具与原本地工具一样需要 Python 3 和 PyYAML（Ubuntu 的 `python3-yaml`）。基础 preview 和默认设施测试保持只依赖 Python 标准库。配置读取兼容初始化/系统设置由 Viper 回写的 YAML，以及初始 JSON。

```bash
make frontend-install
make setup-hooks
make preview
python3 -B scripts/preview_network.py configure \
  --host 192.168.0.152 --port YOUR_FREE_LAN_PORT \
  --hostname YOUR_PREVIEW_HOSTNAME \
  --tunnel-id YOUR_PREVIEW_TUNNEL_UUID \
  --credentials "$HOME/.cloudflared/YOUR_PREVIEW_TUNNEL_UUID.json"
python3 -B scripts/preview_identity.py --admin-username dev-admin
make preview
make preview-check
```

配置器需要共享目录中的 bootstrap 凭据用于创建专属 Client，及 `gva-directory` 服务密钥；只有初始化时使用 bootstrap。运行时平台使用自己的 Client 和共享目录服务客户端。后者保留已有 `kc-admin-api` scope 及用户管理权限。preview 私有配置写入后迁移身份表、安装最小权限角色、显式绑定管理员，最后启动；重试复用 Client secret 与实例加密密钥，不自动重绑冲突身份。

`--admin-username dev-admin` 显式选择已有管理账号做本地 ID 1 的绑定，不重置其密码。自动验收使用独立的共享 `gva-preview-check` 账号，首次在各 preview 登录时只取得最小权限；私有密码放在共享目录 `preview-check-credentials.json`，不会给它管理员角色。该账号已存在而私有凭据丢失时配置器停止，需显式恢复，不能自动重置账户。

普通平台用户应由 Keycloak 管理台创建；无需保存其密码到 preview。实例的 `identity.json` 只引用验收凭据文件，`preview-status` 返回该账号与可用凭据位置，不再返回被禁用的本地 admin 密码。配置器和验收不向 stdout 输出凭据。

`make preview-check` 在身份模式下实际走公网 OIDC 授权码/PKCE、回调、Cookie 刷新、用户信息与本地退出，检查旧密码入口拒绝；不尝试被停用的 `/base/login`。网络入口会先于 OIDC 验收启动，refresh 失败会恢复旧应用和配置。默认未启用身份的 preview 继续验证原管理员登录。

验收网络 I/O 失败时至多重新开启三次完整登录事务，每次使用新的浏览器 Cookie、state 和授权码；不会重放已使用的授权码或已轮换的刷新凭据。凭据错误、权限错误和 HTTP 认证拒绝直接失败。

修改代码后执行 `make verify`、`make verify-all`、`make preview-refresh`、`make preview-check`，交付核对 `sourceChanged=false`。脚本默认代理关闭，探测使用明确 User-Agent；不修改 Cloudflare 安全规则。

## 本开发机的出站解析

本机实测域名经透明出站转发会间歇 TLS EOF，使用公开 DNS 的真实 IPv4 地址连接则成功；清理 DNS 缓存未稳定解决。当前使用独立回环 CONNECT relay，只允许共享认证及已登记的 preview 域名，通过 Cloudflare DoH 按 DNS TTL 解析公开 IPv4；客户端仍用原 hostname 完成 TLS 握手和证书验证。未修改系统 hosts、全局代理路由或 Cloudflare 安全规则。

这是开发机的可选网络适配，网络正常的主机无需安装。它的服务、代码副本和配置均位于共享状态目录，preview stop/destroy 不停止它。新增本机 preview 的域名时先加入明确的白名单：

```bash
python3 -B scripts/preview_egress.py install \
  --host gva-auth.zhiteng.win --host YOUR_PREVIEW_HOSTNAME
systemctl --user status gva-shared-auth-egress.service
```

然后执行 preview_identity 配置。配置器将 relay 地址写入私有 profile/network 配置：Python 仅对 HTTPS 探测使用它；Go 的 `GVA_IDENTITY_HTTP_PROXY` 仅作用于认证 HTTP Client，不改变应用其他出站请求。该变量只接受显式 `http://127.0.0.1:非特权端口`。Keycloak 的签名退出通知通过每个 preview 的独立 LAN 网关直达，不依赖公网解析；浏览器登录、OAuth 回调和退出返回继续使用公开 HTTPS 域名。

显式跨 preview 冒烟：`python3 -B deploy/keycloak/preview-smoke.py`。它创建临时回环实例和独立 Client，在两个 SQLite 中验证同一 subject 的首次建档、最小权限、重复登录及跨环境 Token 拒绝；销毁临时 preview 后检查主 preview 登录和共享 issuer 仍有效，再验证共享 Keycloak 的真实签名退出通知。结束时删除测试 Client、停用临时账号，保留主 preview 的历史映射；失败时仍尝试清理，停止失败则保留临时状态。普通 verify 不连接实际 Keycloak。

2026-11-27 已通过完整门禁和上述真实双实例冒烟；存量 `test_user01` 保留且启用。旧的 18081/18888 手工应用进程已停止，当前使用独立 embed preview；8888 主平台、`gva-dev1` 及其数据保持运行。Agent 无可用浏览器，人工页面验收未执行。

## 配置依据

按 Keycloak 的[固定 hostname 配置](https://www.keycloak.org/server/hostname)设置完整 HTTPS URL；认证端口仅发布到回环，cloudflared 通过 HTTP 到达本地，使用 `xforwarded` 识别 HTTPS origin，见[反向代理说明](https://www.keycloak.org/server/reverseproxy)。没有公开健康管理端口 9000。认证隧道生命周期与每个 preview 的局域网/公网服务分开。

### 夜莺站点的账号登录

仓库的本地、共享及公司新建 Keycloak 都只读挂载 `nightingale-ops`。使用[公司安装器](../company-install/README.md#联动夜莺站点)时，`NIGHTINGALE_LAN_CLIENTS` 中登记的站点自动选择该主题并配置本站的本地管理员入口。外部服务需先将 `deploy/keycloak/themes/nightingale-ops` 只读挂载到 `/opt/keycloak/themes/nightingale-ops`。

手工接入已有客户端时，只在目标夜莺站点的 LAN OIDC 客户端设置 `attributes.login_theme=nightingale-ops`，并将 `baseUrl` 设为该夜莺站点的 HTTPS 根地址。保留客户端的 `/callback` 回调、授权码流程和 PKCE 设置。新版夜莺默认启用 `Center.SiteAccess.LANBrandedLogin`。站点登记且登录客户端就绪后，用户从夜莺登录入口直接看到夜莺样式的账号密码表单，Keycloak 继续执行账号验证和首次改密。

回退时先关闭夜莺的 `LANBrandedLogin`，再恢复该客户端原有的 `login_theme` 与 `baseUrl`。
