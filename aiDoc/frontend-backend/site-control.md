# V1.7 托管中控

致慧 管客户、人员、站点与访问许可。Keycloak 管人员认证。夜莺使用原有角色、用户组及业务组权限，对有访问许可的用户逐个资源复核。院方线下确认的范围登记在站点中，由有权的 致慧 管理员配置。

每个客户登记一个主站点。客户员工批准名册与夜莺旧账号关联只同步至该主站点。

## 开通顺序

1. 为运行环境设置 致慧 的 Keycloak Client、回调及管理服务账号。在 Keycloak 的浏览器流程中配置实际 MFA，给应用启用与该流程对应的 ACR。站点中控使用 `identity.require-company-admission: true`、`identity.console-mfa-acr` 和 `GVA_SITE_CONTROL_ENABLED=true`。
2. 迁移身份表后，用 `go run ./cmd/identity -config <private.yaml> -user-id <id> -console-admit` 准入首个已绑定的公司管理员。设置 `GVA_SITE_CONTROL_ADMIN_USER_IDS` 指定中控管理员。具备用户管理权限的中控管理员可在「新增用户」同时开通准入，也可在「用户管理」开通或撤销已有绑定账号的准入。启用且获准入的公司账号可用于工程师派工。管理命令的 `-console-deny` 也可撤销准入。
3. 配置额外的机器 mTLS 入口。环境变量为 `GVA_SITE_CONTROL_TLS_BIND`、`GVA_SITE_CONTROL_TLS_CERT_FILE`、`GVA_SITE_CONTROL_TLS_KEY_FILE` 和 `GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE`。客户端 TLS 证书按站点登记 SHA-256 指纹。机器入口只允许指定同步或远程网关接口。管理员使用普通 致慧 Web 入口。
4. 在「客户与站点」建档，填写固定远程 HTTPS origin、院方线下约定，登记站点同步、远程网关证书指纹。夜莺同步业务组后，可选院方允许的范围。空选项表示开通时允许全部当前同步的业务组。续期保留原批准范围，勾选范围更新后才加入已获批准的新组。授权历史逐版本保存时间、范围、操作人和院方约定。
5. 在「工程师派工」选客户并一次选择多名现有公司人员。派工可在建站前或建站后进行。站点就绪后另开通有有效期的 Web 授权。从客户派工名单移除人员时会结束该关系并撤销其在该客户的各渠道授权。
6. 核对夜莺同步并确认所需权限。工程师从「我的客户」进入站点。网关和夜莺的回调分别为 `/access/callback`、`/site/v17/callback`，均注册在同一站点 HTTPS 入口，分别使用独立 Client。网关和夜莺分别认证同一 Keycloak 人员。

## 客户员工开户

1. 按[共享 Keycloak 部署手册](../../deploy/keycloak/SHARED.md)核对 Realm 的邮箱策略和开户身份标记。打开「客户与站点 → 客户人员 → 新增客户员工」，选择所属客户，填账号、姓、名和临时密码。手机和邮箱可选，作为 致慧 联系资料。开户人员私下交付临时密码。致慧 和夜莺保留业务及身份关联，凭据由 Keycloak 管理。
2. 开户失败时在开户记录里继续同一申请。恢复已创建的身份会沿用首次写入的临时密码。原邮件邀请可查询。历史邀请若已在 Keycloak 建号，可核对后使用「登记已有身份」，再为该人员重置临时密码。旧账号关联失败时可更正已核验的用户名。
3. 站点同步后，员工从自己的夜莺入口登录。Keycloak 验证临时密码并要求设置新密码。授权完成后，夜莺核对本站员工名册，再建立本地会话。院方管理员在夜莺按岗位分配业务角色和业务组。
4. 员工忘记密码时，授权管理员在人员页核对所属客户和身份后设新临时密码。已建站的客户需要先升级夜莺并确认站点同步支持旧会话撤销。重置成功后新版名册同步到夜莺，旧会话及刷新凭据失效。Keycloak 同步中断时可在人员页继续重置。

## 路由与状态

- 浏览器 `GET /site-control/my-sites` 按派工返回客户、站点和 Web 授权。未配置站点时状态为 `no-site`，页面禁止进入夜莺。其他状态为 `ready`、`unauthorized`、`scheduled`、`expired`、`syncing`、`offline`。浏览器 `POST /site-control/launch` 传 `siteId`，返回固定站点入口及短时一次性凭证。派工、本地权限、站点健康和授予访问的状态各自判断。
- 后台 `GET /site-control/overview` 返回配置、开户记录和当前可派工的公司账号，`GET /site-control/person-status` 核对激活和名册，`GET /site-control/grant-history` 和 `GET /site-control/audit` 分页返回授权版本及访问记录。`POST /site-control/employee` 开户，`POST /site-control/employee/reset-password` 重置临时密码。`POST /site-control/{tenant,site,person,assignment,grant,revoke}` 执行其他管理动作。保存派工携带客户 ID、修改后的工程师 ID 列表以及打开表单时的名单，遇到并发修改需要刷新。续期携带授权 ID 和期望版本。
- 机器 `GET /api/site-control/agent/snapshot` 获取该证书对应站点的完整版本，`POST /api/site-control/agent/ack` 确认本地已应用的版本、实际业务组、各渠道就绪权限和关联失败的人员。远程入口通过 `/api/site-control/gateway/consume`、`/api/site-control/gateway/check` 核验凭证、原始 致慧 会话及当前权限。退出发起跳转的 致慧 会话后，其远程维护会话也失效。
- 远程访问为每站点配置一个 `server/cmd/site-access-gateway` 实例，并经受控 OpenVPN 网络指向夜莺 mTLS 入口。上线只公开受控网关 origin，夜莺站点 mTLS 端口在批准的网段。关闭 Web 授权只撤对应站点的远程访问。

## 交付 OpenVPN 站点连接服务

公司接入主机独立运行 OpenVPN 服务端，详见[服务端部署](../../deploy/site-vpn/README.md)。夜莺的 Compose 安装可同时部署独立的站点连接服务。VPN、站点同步 mTLS 和工程师登录分别使用各自的凭据。

1. 在公司侧登记站点，按站点 UUID 分配固定隧道地址，准备现有网关至夜莺的 mTLS 配置。通过 `GVA_SITE_VPN_CONFIG` 启用签发服务。按现有流程登记站点同步及远程网关证书。
2. 授权管理员打开「客户与站点 → 站点 → VPN 接入」，生成 10 分钟有效的单次接入码，交给本站部署人员。重新生成会使先前未使用的码失效。
3. 客户安装独立连接服务，输入接入码。连接服务在本机生成私钥，通过 HTTPS 申请本站 VPN 证书并主动拨号。已部署站点保持证书和配置状态卷，并在证书到期前续期。
4. 检查 VPN、网关至夜莺的 mTLS 探测和站点同步，再启用工程师远程访问。演练连接服务重启、故障恢复及站点撤权，确认院内入口可单独运行。

接入码只用于本站 VPN 配对。更换站点连接主机时，旧 VPN 证书按公司接入主机的 CRL 流程吊销。按现有站点授权管理操作工程师的 Web 权限。

## 开通微信端

1. 为小程序及公众号登记实际 AppID、业务域和回调域。小程序配置微信请求域和绑定入口，在 `miniapp` 开发者工具项目中设置 `project.config.json` 的 AppID 及 `config.js` 的 致慧 HTTPS origin。两个微信渠道使用各自 AppID 下的 OpenID。
2. 设置 `GVA_SITE_WECHAT_CONFIG` 指向私有 JSON。字段为 `miniAppId`、`miniSecret`、`origin`、`issuer`、`clientId`、`clientSecret`、`requiredACR` 和 `sitesFile`。给独立 Keycloak Client 注册 `{origin}/api/site-wechat/bind/callback`。设置 `GVA_SITE_WECHAT_OFFICIAL_APP_IDS` 为允许独立绑定的服务号 AppID 列表，用逗号分隔。
3. 在 `sitesFile` 的数组中逐个登记 `siteId`、夜莺 VPN HTTPS `origin` 和 `rootCAFile`。小程序使用 `certificateFile`、`keyFile`、`mobileKeyFile`，通知使用 `notifyCertificateFile`、`notifyTLSKeyFile`、`notifyKeyFile`。两个渠道的客户端证书和签名密钥各自独立，对应夜莺机器入口的证书指纹和签名密钥。公众号进程通过 `GVA_SITE_CHANNEL_CONFIG` 指向这份站点配置。
4. 设置 `GVA_SITE_OFFICIAL_CONFIG` 指向私有 JSON 数组。每个条目含 `appId`、`label`、`secretFile`、HTTPS `origin`、`miniAppId`、`templates`。模板条目含 `id`、`summaryField` 和可选的 `includeRuleName`。把 `{origin}/api/site-official/start?appId=<appId>` 配到公众号菜单。部署前用实际服务号和获批模板验证 OAuth、关注查询、授权接收、投递和小程序路径。
5. 在 致慧「微信渠道」按客户打开小程序或通知开关，为用户另开对应的渠道许可，再核对绑定和投递记录。夜莺继续按本地规则选择候选接收人。公众号重新核对关注、绑定、接收许可、模板、有效期及当前夜莺告警权限，再通过小程序携带不透明引用打开详情。

## 灰度与回退

1. 先在隔离双站点通过登录、业务组权限、单备注并发、各渠道撤权、OpenVPN 断线及重连。预览中的 Keycloak 回调、Web 网关、夜莺 mTLS 和微信渠道各自按试点配置启用。
2. 用实际试点站点证书和客户批准的业务组核验。确认旧账号本地 ID、角色、业务组和历史审计；启用夜莺院内只读宽限时，演练断线和本地应急。
3. 灰度回退时下线受影响站点的远程网关入口，并在 致慧 关闭该站点的小程序和通知，检查现有会话及待发消息。夜莺院内入口、采集和历史业务数据继续由原服务提供。
