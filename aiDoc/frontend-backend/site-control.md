# V1.7 托管中控

致慧管理客户、人员、站点、派工和访问时段。Keycloak 验证人员身份。支持本地分配模式的工程师 Web 授权由夜莺管理员管理角色、团队和业务组。旧版 Web 授权、小程序和告警通知继续使用中控登记的院方批准业务组。

每个客户登记一个主站点。客户员工批准名册与夜莺旧账号关联只同步至该主站点。

## 自动接入客户站点

中控管理员在「客户与站点 → 客户站点 → 新增站点」选择客户，填写站点名称、院内夜莺地址和院方实际确认的范围。开通自动接入的环境默认选中该方式。允许像 `http://192.168.0.30:17000` 这样的院内 HTTP(S) 私网 IPv4 地址。此字段用于标识站点和生成手动 OIDC 的院内回调。网关访问始终使用 VPN 隧道内的 mTLS 服务，外部浏览器入口由中控生成。

| 操作 | 契约及结果 |
| --- | --- |
| 查询配置 | `GET /site-control/overview` 返回 `autoConnect`。管理员可用 `onboardingGuide` 下载 7 天内有效的通用接入说明。说明无客户数据，内容更新后旧链接失效。 |
| 登记站点 | `POST /site-control/site` 使用 `autoConnect=true`、`localOrigin`、`tenantId`、`name`、`consent`，不提交远程地址或证书指纹。中控复用客户的 VPN 登记，尚未登记时从受管地址池分配。 |
| 网关注册 | 建站只注册中控网关客户端，回调为站点 HTTPS 域名的 `/access/callback`。可用 `POST /site-control/site/oidc` 重试。自动站点的 `oidcReady` 仅代表网关注册结果。 |
| 夜莺登录 | 管理员在「客户站点 → SSO 配置」调用 `POST /site-control/site/oidc/native`（`siteId` 和 `localOrigin`），将完整 TOML 手动粘贴到夜莺「单点登录管理 → OIDC」。院内 `ClientId` 和远程 `RemoteClientId` 分用独立密钥，各自只注册 `/callback` 和 `/site/v17/callback`。两个客户端默认启用 `nightingale-ops` 主题。旧版单客户端配置须重新导出并整体替换，保留原有 Keycloak 客户端。将新配置保存到夜莺后生效。重复导出同一配置沿用密钥。 |
| 颁发接入码 | `POST /site-control/vpn/code` body 的 `siteId` 必须为站点的 `vpnSiteId`。签发与夜莺登录配置、网关注册相互独立。自动站点使用 `随机值.v2.Base64URL(中控HTTPS地址)`，从中控登录回调提取可信源，完整码仅保存摘要，10 分钟有效。新码使前一枚未用码失效。纯 VPN 保留原格式。 |
| 配对与续签 | `POST /site-vpn/enroll` 接收一次性 `code` 和三份独立的 `csrPem`、`agentCsrPem`、`ingressCsrPem`。续签改用 `POST /site-vpn/renew` 及 `renewalToken`。响应顶层 `siteId` 是 VPN 标识，`siteAccess.siteId` 是业务站点标识。旧 VPN 专用续期令牌不能领取新增业务凭据。已有 VPN 的客户在原机粘贴新站点码即可升级。桥接模式的 `siteAccess` 同时下发 `vpnSubnet`、`controlTarget` 和 `issuerTarget`，均由中控受管网络配置生成。直连模式省略这三项。身份来源用于匹配授权，身份服务转发地址仅用于网络连接。接入和续签均不下发 OIDC 客户端 ID 或密钥。 |
| 核对连接 | `GET /site-control/vpn/status?siteId=<vpnSiteId>` 显示 VPN、同步、网关、到期时间、根指纹与可选的固定目标。内网 VPN 地址需要院端具备相应路由。签发成功、名册已同步、网关探测通过以及医院电脑可登录需要分别核验。 |

- 签发绑定三份公钥。同机正常续签保留业务授权、网关登录状态和本站信任根。更换密钥后用新码配对或解除 VPN 绑定，原机器身份和站点授权随之撤销。原批准业务组保留供复核，新设备同步后由管理员在站点编辑中确认。复核前不能发放依赖中控范围的授权。遗失设备需要同时按 VPN CA 流程吊销旧 VPN 证书并断开旧连接。
- 证书和登录密钥不能出现在概览、前端日志、审计或文档下载中。夜莺私钥在院端生成，中控网关私钥与本站签发材料加密保存在中控。后台需备份身份加密密钥和受管配置。
- 院内无互联网的电脑可使用本站 HTTPS 域名和受限统一登录转发。仅在院内 DNS 将这两个域名指向连接服务的 LAN 地址，核对根证书 SHA-256 后在组织受管设备上安装。院外访问需把站点域名的公网解析指向公司侧 HTTPS 网关。[部署步骤](../../deploy/site-vpn/README.md#自动接入与独立网络空间)
- 使用临时测试库执行 `cd server && GVA_TEST_N9E_DIR=/absolute/nightingale go test ./plugin/sitecontrol -run TestAutomaticNightingale -count=1`。该测试使用隔离的签名身份服务、临时连接服务与夜莺测试入口，验证双向 TLS、两次 OIDC 回调、授权撤销和续期。未提供夜莺工作树时测试跳过。

### 为已配对的站点指定公网别名

在私有自动接入配置的 `browserSites` 中，以业务站点 UUID 为键填写 `{"label":"hosp-a","consoleAuth":true}`。在 `publicDomain=access.example.org` 下，该站点的浏览器入口为 `https://hosp-a.access.example.org`。标签须为独立、不重复的小写 DNS 标签，最长 36 个字符，不能以 `n9e-` 开头。未配置的站点继续使用原入口和认证策略。

1. 为别名配置 DNS、可信证书和精确的 Nginx 虚拟主机。保留 Host 和 Origin，转发至中控的 `gatewayListen`。该监听器只绑定回环地址，容器部署时需从中控网络空间接入，不能直接公开机器端口。
2. 在 Keycloak 将本站 `gva-site-gateway-<UUID>` 的回调设为新入口加 `/access/callback`。仅当 `consoleAuth` 为真时，选择与中控相同的浏览器流程、认证等级映射、默认和最低 ACR。保持 PKCE S256 和原客户端密钥。
3. 已配对的夜莺保留原机器域名、证书、远程客户端和兑换授权码所用的回调。仅在认证域名的反向代理将该站点原始 HTTPS 地址加 `/site/v17/callback` 的 Location 精确转发到本站新域名同一路径，保留查询串。不可用通配符跨站点替换。
4. 重启中控并从「我的客户」进入。校验两个回调均返回同一公开域名、名册已同步且网关健康。正常登录仍要求有效派工、Web 授权和中控会话。撤销别名时同步还原网关客户端、入口和代理配置。

## 开通顺序

1. 为运行环境设置致慧的 Keycloak Client、回调及管理服务账号。站点中控使用 `identity.require-company-admission: true`、与客户端浏览器流程匹配的 `identity.console-mfa-acr` 及 `GVA_SITE_CONTROL_ENABLED=true`。正式安装入口默认配置密码流程，可按部署设置启用二次认证。见[公司中控安装](../../deploy/company-install/README.md)。
2. 公司安装器自动准入首个超级管理员。手工部署可在迁移身份表后，用 `go run ./cmd/identity -config <private.yaml> -user-id <id> -console-admit` 准入已绑定的公司管理员。默认按当前会话的超级管理员角色 `888` 授予管理权限，设置 `GVA_SITE_CONTROL_ADMIN_USER_IDS` 后以显式名单为准。两种模式均要求账号启用、已准入、当前角色有效。具备用户管理权限的中控管理员可在「新增用户」开通准入，也可在「用户管理」开通或撤销准入。管理命令的 `-console-deny` 也可撤销准入。
3. 配置额外的机器 mTLS 入口。环境变量为 `GVA_SITE_CONTROL_TLS_BIND`、`GVA_SITE_CONTROL_TLS_CERT_FILE`、`GVA_SITE_CONTROL_TLS_KEY_FILE` 和 `GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE`。客户端 TLS 证书按站点登记 SHA-256 指纹。机器入口只允许指定同步或远程网关接口。管理员使用普通 致慧 Web 入口。
4. 自动接入按上节操作。使用「手动配置」时，在「客户与站点 → 客户站点」登记固定远程 HTTPS 地址、院方约定、站点同步及网关证书指纹。保存时为夜莺和 VPN Web 网关注册各自的 Keycloak Client。新建的夜莺客户端默认选用 `nightingale-ops`，网关沿用原有登录策略。通过站点行下载 OIDC 配置包，将 `site-oidc.toml` 中的字段合入夜莺现有 `[Center.SiteAccess]`，安装配置指向的私有 `site-oidc.secret`，并将 `gateway-oidc.json` 的字段合入该站点网关配置。证书、签名密钥和 VPN 地址沿用站点的接入配置。若注册暂不可用，可从站点行重试。需要客户员工 Web、旧版工程师 Web、小程序或告警通知时，可在夜莺同步后选院方允许的业务组。留空时取新开授权当时的全部同步组。旧版续期保留原批准范围，选择更新范围后才加入新组。
5. 在「工程师派工」选择客户和已启用的账号。派工只校验账号启用状态，允许没有统一身份、中控准入或角色的账号按用户 ID 登记，不会开通登录或数据权限。派工可在建站前或建站后进行。站点就绪后另开通有有效期的 Web 授权。本人选项会禁用，须由其他管理员开通或续期。从客户派工名单移除人员时会结束该关系并撤销其在该客户的各渠道授权。
6. 站点和远程网关都确认支持本地分配模式后，新开工程师 Web 授权默认由夜莺管理数据范围。旧授权续期时保留原模式，管理员可以显式选择改为夜莺本地分配。切换产生新的授权版本，工程师重新进入；旧授权记录可在历史中查看。变更中控登记的业务组只影响仍依赖中控范围的授权。
7. 核对夜莺同步并确认所需权限。工程师从「我的客户」进入站点。网关和夜莺的回调分别为 `/access/callback`、`/site/v17/callback`，均注册在同一站点 HTTPS 入口，分别使用独立 Client。网关和夜莺分别认证同一 Keycloak 人员。
8. 在「站点访问授权」可选指定人员或客户全员。批量只新增当前符合条件、从未有过该站点和渠道授权的员工。已有记录全部跳过，过期用「续期」，撤销后须从原记录明确选择「重新授权」。撤销保留历史。客户通过「客户站点」里的「客户访问入口」完成 Keycloak 登录，再经 VPN Web 网关打开获授权的夜莺。夜莺继续按当地角色和业务组权限复核。

客户访问入口读取 `GVA_SITE_CUSTOMER_OIDC_CONFIG` 指向的私有 JSON，包含 `clientId`、`clientSecret`、`requiredACR`。在同一 Realm 为这个独立 Client 注册 `/api/site-control/customer/callback`，将 `acr` 和 `basic` 纳入默认客户端范围。保留 `requiredACR` 和 `browserFlowId` 作为夜莺远程网关的认证配置。默认情况下客户入口和自动注册的微信客户端沿用该认证策略。站点注册使用 Keycloak 服务账号的 `create-client` 权限。用于预览时，可在已有身份配置上执行 `scripts/preview_identity.py --site-control-oidc --customer-mfa-flow <流程名称>`。

在中控已使用账号密码登录的环境，可在上述私有 JSON 中添加 `consolePasswordFlowId`，值为中控账号密码浏览器流程的 Keycloak UUID。客户门户和自动注册的微信登录会请求并校验中控的 `identity.console-mfa-acr`（例如 `company-password`），保留原来的客户端、回调和微信绑定。网关继续使用原认证等级。使用独立 `GVA_SITE_WECHAT_CONFIG` 的部署仍遵循该文件的登录设置。

切换已有环境时，需同步将客户门户和微信绑定两个客户端的浏览器流程、ACR 映射（密码等级 1）、默认和最低 ACR 设置为中控相应值，将登录主题设为 `gva-console`，再重启中控。保留各自的回调地址和密钥。回滚时同时恢复两个客户端与私有配置。

## 签发站点客户端证书

在中控机器入口使用单张客户端 CA 证书时，可将 `GVA_SITE_CONTROL_TLS_CLIENT_CA_KEY_FILE` 指向与 `GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE` 匹配的 CA 签名私钥，使用绝对路径，私钥权限为 0600 或 0400。预览环境在私有 `identity.json` 的 `siteControlMachineTLS` 中配置 `clientCAKeyFile`，刷新预览后生效。未启用在线签发时仍可手动登记外部证书指纹。切勿将 CA 私钥放进站点包、上传目录或仓库。

1. 中控管理员打开「客户与站点 → 客户站点 → 签发证书」，选择客户并确认。也可以在新增或编辑站点时选择客户后签发。每次调用 `POST /site-control/site/certificates` 会生成一对新证书，期限为 365 天，最晚到客户端 CA 到期日。签发不会自动替换现有绑定。
2. 在当前弹窗下载 AES-256 加密 ZIP 并安全保存随机密码。服务器仅记录签发批次、客户、指纹、到期时间和操作审计。关闭弹窗后无法找回私钥或密码。使用支持 AES 的解压工具，将 `agent.crt` 和 `agent.key` 安装到夜莺同步服务，将 `gateway.crt` 和 `gateway.key` 安装到访问中控的远程网关。各自的私钥仅允许对应服务读取。包内另附签发 CA 公钥证书 `ca.crt` 和 `fingerprints.json`。这些证书与 OpenVPN、网关访问夜莺所用凭据分开管理。
3. 点击「填入站点指纹」，核对客户与 SHA-256 指纹，填写站点信息后保存。已签发的两张证书必须来自同一客户、同一批次并符合相应用途。更换已绑定指纹并保存会使原证书失效并撤销本站现有访问授权，需协调切换时间并重新授权。

## 客户员工开户

新开户的登录账号在夜莺首次建档时用作用户名，最多 64 个字符。保留 root、admin 和 ZT_ 前缀，禁止空白。名册只向本客户主站点提供已完成开户且身份匹配的 username。localUsername 仅用于已核验旧账号，不能用同名自动关联。站点首次建档分配「员工只读」及「员工团队」，后续权限由夜莺管理员维护。已建档账号保留本地名称及原有权限。升级时先更新中控，再更新夜莺。

1. 按[共享 Keycloak 部署手册](../../deploy/keycloak/SHARED.md)核对 Realm 的邮箱策略和开户身份标记。打开「客户与站点 → 客户人员 → 新增客户员工」，选择所属客户，填账号、姓、名和临时密码。手机和邮箱可选，作为 致慧 联系资料。开户人员私下交付临时密码。致慧 和夜莺保留业务及身份关联，凭据由 Keycloak 管理。
2. 开户出错时在新增表单里提示，修改后可直接重新提交。人员列表只显示已登记人员。相同资料在同一表单重试时复用请求编号，已创建的身份沿用首次设置的临时密码。原邮件邀请可查询。历史邀请若已在 Keycloak 建号，可核对后使用「登记已有身份」，再为该人员重置临时密码。旧账号关联失败时可更正已核验的用户名。
3. 站点同步后，员工从自己的夜莺入口登录。Keycloak 验证临时密码并要求设置新密码。授权完成后，夜莺核对本站员工名册，再建立本地会话。院方管理员在夜莺按岗位分配业务角色和业务组。
4. 员工忘记密码时，授权管理员在人员页核对所属客户和身份后设新临时密码。已建站的客户需要先升级夜莺并确认站点同步支持旧会话撤销。重置成功后新版名册同步到夜莺，旧会话及刷新凭据失效。Keycloak 同步中断时可在人员页继续重置。

## 单独删除站点或客户员工

在「客户与站点」打开「客户人员」时，页面按当前客户筛选结果自动查询身份和名册状态，最多并发四个请求。列表刷新或切换客户会取消旧查询。单行可刷新或重试，本地小程序账号使用本地关联状态。

管理员确认删除时，页面提交 `{id, tenantId}`。服务端核对记录归属，在同一个事务中撤销相关授权，清除访问凭据，保留授权版本与审计记录。

- `POST /site-control/site/delete` 删除业务站点、机器身份、中控侧登录配置和关联的离线 VPN。有关联 VPN 时须能核实其离线状态。保留客户、员工、派工及独立 VPN。客户侧设备保留。网关、院内和远程登录的专属 Keycloak 客户端排入清理队列。
- `POST /site-control/employee/delete` 删除客户员工的业务记录、关联开户或邀请记录及客户门户会话，更新站点名册版本。夜莺下次同步时接收新名册。仅当本地开户记录、身份来源、Subject 和 Keycloak 业务 ID 全部匹配时，清理本系统开立的专属员工账号。登记的已有身份与 GVA 用户保留，仅解除本地关联。工程师、开户中和密码重置中的人员不能通过此接口删除。

整户删除使用相同规则。删除事务与清理任务同时提交。未完成的任务保存在数据库，重启后继续，失败两分钟后重试。后台概览 `cleanup` 按状态返回数量，访问审计记录完成、权限不足、归属冲突或暂不可用。清理按业务标识执行，不通过名称匹配，不自动处理上线前已删除的记录。
新客户端加密保留独立的 Keycloak 注册令牌。历史客户端用原密钥验证，再按服务端 UUID 删除。缺少查询或删除权限时保留任务，请由身份管理员核对专属客户端权限。无需向全域授予客户端管理权限。

## 路由与状态

- 浏览器 `GET /site-control/my-sites` 按派工返回客户、站点和 Web 授权。未配置站点时状态为 `no-site`，页面禁止进入夜莺。其他状态为 `ready`、`unauthorized`、`scheduled`、`expired`、`syncing`、`mapping-error`、`offline`。浏览器 `POST /site-control/launch` 传 `siteId`，返回固定站点入口及短时一次性凭证。派工、本地权限、站点健康和授予访问的状态各自判断。
- 对当前工程师已生效但尚不能启动的 Web 授权，可选字段 `pendingReason` 区分站点心跳异常（`site-offline`）、网关异常（`gateway-offline`）、等待新版回执（`version-pending`）、账号关联失败（`mapping-error`）、本地权限模式未就绪（`local-scope-pending`）、未确认该授权（`grant-pending`）和业务组不可用（`group-unavailable`）。不返回其他人员、组标识或凭据。缺少字段时按原状态展示。
- “我的客户”在前台等待版本或授权回执时每 5 秒刷新列表，连续自动刷新至多 12 次。到期、请求失败或离开页面即停止，手动刷新可重新查询。该间隔不代表生效时限，只有用户点击才会发起访问，服务端始终重新校验。
- 后台 `GET /site-control/overview` 返回配置、开户记录和当前可派工的公司账号，`GET /site-control/person-status` 核对激活和名册，`GET /site-control/grant-history` 和 `GET /site-control/audit` 分页返回授权版本及访问记录。`POST /site-control/employee` 开户，`POST /site-control/employee/reset-password` 重置临时密码。`POST /site-control/{tenant,site,person,assignment,grant,revoke}` 执行其他管理动作。保存派工携带客户 ID、修改后的工程师 ID 列表以及打开表单时的名单，遇到并发修改需要刷新。同时提交 `expectedSiteVersion`（尚无站点传 0），移除工程师前核对授权影响。
- 编辑站点携带 `expectedVersion`。变更约定、证书、远程地址或批准范围前确认受影响的授权并提交 `confirmRevocation`。范围复核另传 `confirmScope`。停用员工携带 `confirmDeactivation` 和 `expectedSiteVersion`。仅修改小程序时使用 `POST /site-control/site` 的 `mobileOnly`，同时修改公众号时用 `POST /site-control/official/site`，提交版本、小程序开关和公众号设置，在一个事务内处理渠道变更、模板和撤权。
- 新增或编辑授权携带 `expectedSiteVersion`、`expectedGroups` 和 `webScope`。批量 `POST /site-control/grant/customer` 还须传预览中新加的人员 ID 列表 `expectedPeople`。任一不一致则整批回滚。编辑、续期、重新授权或撤销均需 `grantId` 和 `expectedVersion`。仅对已撤销记录显式提交 `restore=true`。
- 列表分开展示授权时段、同步回执和网关状态。`remoteSsoExported` 只表示已生成双客户端配置，登录需要在目标夜莺验证。门户进入和退出保留同源校验，来源缺失或跨域的提交会被拒绝。
- 机器 `GET /api/site-control/agent/snapshot` 获取该证书对应站点的完整版本，`POST /api/site-control/agent/ack` 确认本地已应用的版本、实际业务组、各渠道就绪权限和关联失败的人员。远程入口通过 `/api/site-control/gateway/consume`、`/api/site-control/gateway/check` 核验凭证、原始 致慧 会话及当前权限。退出发起跳转的 致慧 会话后，其远程维护会话也失效。
- 客户员工 Web 授权（含全员批量新增）须提交非空的已批准业务组预览，`webScope` 为空。仅工程师支持 `site-local`。存量误配的员工授权须单独编辑，复核站点范围后，提交 `updateScope: true`、当前站点及授权版本和 `expectedGroups`，确认后生成新版本。名册已收但授权未就绪时，请检查员工首次统一登录、站点团队与业务组权限。
- 工程师快照的 `username` 和 `name` 分别取致慧公司用户名和昵称，未设昵称时用用户名。`webScope: "site-local"` 表示由夜莺本地分配权限，业务组清单为空。缺少 `webScope` 的授权按旧版处理。站点 ACK 和网关健康报告各自使用 `localWebScope` 声明支持，二者失效时中控暂停此模式访问，已发放的本地分配模式继续要求夜莺确认当前授权版本。
- 远程访问为每站点配置一个 `server/cmd/site-access-gateway` 实例，并经受控 OpenVPN 网络指向夜莺 mTLS 入口。上线只公开受控网关 origin，夜莺站点 mTLS 端口在批准的网段。关闭 Web 授权只撤对应站点的远程访问。

## 交付 OpenVPN 站点连接服务

以下步骤适用于纯 VPN 和旧版手动配置。新建业务站点请走上方「自动接入客户站点」流程，在夜莺只粘贴一次站点码。

公司接入主机独立运行 OpenVPN 服务端，详见[服务端部署](../../deploy/site-vpn/README.md)。夜莺的 Compose 安装可同时部署独立的站点连接服务。VPN、站点同步 mTLS 和工程师登录分别使用各自的凭据。

1. 在公司侧登记站点，按站点 UUID 分配固定隧道地址，准备现有网关至夜莺的 mTLS 配置。通过 `GVA_SITE_VPN_CONFIG` 启用签发服务。按现有流程登记站点同步及远程网关证书。
2. 授权管理员打开「客户与站点 → VPN 配置」，生成 10 分钟有效的单次接入码，交给本站部署人员。纯 VPN 码保留关联客户名称。重新生成会使先前未使用的码失效。
3. 客户安装独立连接服务，输入完整接入码。连接服务在本机生成私钥，通过 HTTPS 申请本站 VPN 证书、读取 GVA 确认的客户名称，再主动拨号。已部署站点保持证书和配置状态卷，并在证书到期前续期。
4. 检查 VPN、网关至夜莺的 mTLS 探测和站点同步，再启用工程师远程访问。演练连接服务重启、故障恢复及站点撤权，确认院内入口可单独运行。

纯 VPN 码只用于本站 VPN 配对。更换站点连接主机时，旧 VPN 证书按公司接入主机的 CRL 流程吊销。按现有站点授权管理操作工程师的 Web 权限。

## 独立入口域名

客户门户和微信渠道默认使用中控的 HTTPS 域名。新环境可以在启动中控前配置下列变量。地址仅含 HTTPS 协议、主机名和可选端口，不能带路径、查询参数或末尾斜杠。

- `GVA_SITE_CUSTOMER_ORIGIN` 指定客户门户地址。反向代理转发 `/api/site-control/customer` 及其子路径，Keycloak 客户端回调使用该地址加 `/api/site-control/customer/callback`。
- `GVA_SITE_WECHAT_ORIGIN` 指定后台管理的微信渠道地址。转发 `/api/site-wechat/` 和 `/api/site-official/`。自动注册的微信登录客户端使用该地址加 `/api/site-wechat/bind/callback`。已有渠道保存了创建时的地址，迁移时需要单独核对。独立 JSON 配置的小程序仍使用文件中的地址。

## 开通微信端

公司中控管理员可直接在「托管中控 → 微信渠道」配置小程序和公众号。即使没有微信配置文件，菜单也可用。首次启用渠道时，未预配微信绑定客户端的环境会为绑定回调登记独立的 Keycloak 客户端。自动接入的站点沿用已配对网关。渠道启用后再到「客户与站点 → 客户 → 微信配置」为站点开通。

小程序与公众号分别通过 `/site-control/wechat/settings` 和 `/site-control/official/settings` 读取（GET）和保存（POST）。提交时携带版本号，返回值仅以 `hasSecret` 表示是否设置密钥。密钥加密保存，沿用 AppID 时留空保留原值，换 AppID 必须重新填写。不同 AppID 的用户绑定不能互用。公众号还需配置关联小程序 AppID 和模板，使用中的模板需要先在站点上替换。页面保存后对应渠道以数据库为准，停用不会退回文件配置。

以下步骤包括微信侧设置和已有文件部署方式。新部署使用页面配置和自动接入时，可省略第 2 至 4 步的私有文件设置。公众号菜单链接使用 `{origin}/api/site-official/start?appId=<appId>`。

1. 为小程序及公众号登记实际 AppID、业务域和回调域。小程序配置微信请求域和绑定入口，在 `miniapp` 开发者工具项目中设置 `project.config.json` 的 AppID 及 `config.js` 的 致慧 HTTPS origin。两个微信渠道使用各自 AppID 下的 OpenID。
2. 设置 `GVA_SITE_WECHAT_CONFIG` 指向私有 JSON。字段为 `miniAppId`、`miniSecret`、`origin`、`issuer`、`clientId`、`clientSecret`、`requiredACR` 和 `sitesFile`。给独立 Keycloak Client 注册 `{origin}/api/site-wechat/bind/callback`。设置 `GVA_SITE_WECHAT_OFFICIAL_APP_IDS` 为允许独立绑定的服务号 AppID 列表，用逗号分隔。
3. 在 `sitesFile` 的数组中逐个登记 `siteId`、夜莺 VPN HTTPS `origin` 和 `rootCAFile`。小程序使用 `certificateFile`、`keyFile`、`mobileKeyFile`，通知使用 `notifyCertificateFile`、`notifyTLSKeyFile`、`notifyKeyFile`。两个渠道的客户端证书和签名密钥各自独立，对应夜莺机器入口的证书指纹和签名密钥。公众号进程通过 `GVA_SITE_CHANNEL_CONFIG` 指向这份站点配置。
4. 设置 `GVA_SITE_OFFICIAL_CONFIG` 指向私有 JSON 数组。每个条目含 `appId`、`label`、`secretFile`、HTTPS `origin`、`miniAppId`、`templates`。模板条目含 `id`、`summaryField` 和可选的 `includeRuleName`。把 `{origin}/api/site-official/start?appId=<appId>` 配到公众号菜单。部署前用实际服务号和获批模板验证 OAuth、关注查询、授权接收、投递和小程序路径。
5. 在致慧「客户与站点 → 客户」的客户行打开「微信配置」，设置小程序、公众号和模板。在「站点访问授权」为用户开通对应渠道许可，在「微信渠道」核对绑定与投递记录。夜莺继续按本地规则选择候选接收人。公众号重新核对关注、绑定、接收许可、模板、有效期及当前夜莺告警权限，再通过小程序携带不透明引用打开详情。

站点可启用[基于 OpenVPN 的告警上报](../../deploy/site-vpn/README.md#通过-vpn-接收站点业务告警)。夜莺经隧道向公司 GVA 提交告警、规则和获准候选人 ID。公司侧继续按当前权限向夜莺复核，通过后由已有公众号队列投递。隧道中断期间，夜莺在告警有效期内重试。

指定人员和客户全员授权共用站点渠道开关。选择「小程序」或「告警通知」时，未启用相应渠道会阻止保存。环境已配置对应服务时，可从授权表单打开本站的「微信配置」，启用小程序或公众号并保存。返回后原有人员、时间段保留，需单独保存授权。若站点同步离线或没有可授权的业务组，请先核对夜莺同步与站点批准范围，再点击「刷新站点状态」。网关探测结果不影响创建授权。

若提交时站点渠道已关闭，`POST /site-control/grant` 和 `POST /site-control/grant/customer` 仍拒绝写入，错误信息指明未启用的渠道和「微信配置」入口。

### 查询和解除员工微信绑定

在「客户与站点 → 客户人员」中，微信绑定列显示当前小程序的「已绑定」或「未绑定」。只有已绑定员工的操作栏显示「解除绑定」，确认后刷新状态。查询失败时可重试。

- `GET /site-control/wechat/employee-bindings` 根据发行方和账号主体匹配员工，仅返回当前小程序已绑定员工的 `personId` 和绑定版本 `version`。不返回 OpenID。
- `POST /site-control/wechat/bindings/unlink` 提交 `tenantId`、`personId`、`version`。仅托管中控管理员可操作，服务端核对客户、员工和绑定版本，拒绝已变更的记录。解绑同时撤销该账号在当前小程序的微信免密会话，保留账号登录会话、公众号绑定和站点授权。访问审计记录操作人、客户、员工和时间。

### 内部用户微信绑定

「超级管理员 → 用户管理」在每次查询和翻页后批量获取当前页的微信绑定状态。仅已绑定用户显示「解除绑定」。统一登录和本地账号分别匹配，若同一内部用户同时绑定两种登录方式，按登录方式选择要解除的绑定。

- `POST /user/getUserList` 的 `canManageWechatBindings` 表示当前用户能否管理内部微信绑定。需启用微信配置、通过中控管理员校验并具备用户列表、用户编辑和微信绑定接口权限。
- `POST /site-control/wechat/user-bindings` 接收 `userIds`，每页最多 100 个。返回已绑定的 `userId`、`method`（`sso` 或 `local`）和 `version`。统一登录按内部账号的身份映射查询，本地登录按配置允许的 GVA 用户 UUID 查询。
- `POST /site-control/wechat/user-bindings/unlink` 提交所选记录的三个字段。服务端重新核对角色管理范围、当前账号映射和绑定版本。仅移除该小程序下选定的微信绑定及对应免密会话，保留账号、平台角色、统一身份、公众号和站点授权。访问审计以 `user:<用户ID>` 标识目标用户。

### 小程序统一登录

在中控「微信渠道」配置真实 AppID、AppSecret 并启用小程序。沿用 `GVA_SITE_WECHAT_CONFIG` 私有 JSON 的环境需设置 `enableSSO: true`。Keycloak Realm 关闭自注册，由管理员创建并启用账号。小程序管理后台的 request 合法域名应与小程序实际请求的 HTTPS 地址一致。网页业务域名需要覆盖微信绑定页和 Keycloak 登录页。小程序内嵌的登录页由 Keycloak 验证密码。

| 路由 | 契约 |
| --- | --- |
| `GET /api/site-wechat/mini/auth-options` | 返回 `sso` 和 `localPassword`。客户端按启用项展示账号登录方式。 |
| `POST /api/site-wechat/mini/password/login` | 本地入口启用时，提交 `{username, password}`，返回 `method: local` 的小程序会话。 |
| `POST /api/site-wechat/mini/sso/start` | 无请求体。返回 `data.ticket`、`data.challenge`、`data.loginUrl` 和 `data.expiresAt`。小程序在发起登录的页面内存保留 `ticket`。 |
| `GET /api/site-wechat/bind?channel=mobile&login_challenge=<challenge>` | 小程序在 `web-view` 打开 `loginUrl`。Keycloak 完成认证后回到 GVA，回调页通过微信网页桥自动传递一次性凭据并返回小程序。 |
| `POST /api/site-wechat/mini/sso/resume` | 网页桥未完成返回时，小程序用 `ticket` 查询进度。网页验证完成后得到 `proof`，原网页在 `/bind/resume` 使用回调 Cookie 确认。小程序再提交 `ticket` 和 `proof`，收到 `confirmed: true` 后可用该 `proof` 作为一次性凭据。 |
| `POST /api/site-wechat/mini/sso/exchange` | 传 `{ticket, code}`，其中 `code` 来自网页自动传回的 `receipt`。得到 `token`、`authenticated`、`wechatBound`、`username`、`method` 和 `expiresAt`。 |
| `POST /api/site-wechat/mini/login` | 传 `{code}`，其中 `code` 由 `wx.login()` 生成。已绑定时返回小程序会话。首次使用返回 `authenticated: false`，由客户端引导用户做账号密码登录。 |
| `POST /api/site-wechat/mini/link` | 在账号认证后五分钟内携带该会话的 Bearer 令牌，传新的 `wx.login()` 凭据 `{code}`。成功返回 `wechatBound: true`。任一方已绑定另一账户时返回 HTTP 409。 |
| `POST /api/site-wechat/mini/unlink` | 使用新签发的账号登录会话解除微信绑定，并撤销该账号在当前 AppID 的微信会话。 |
| `POST /api/site-wechat/mini/logout` | 结束当前 Bearer 会话。 |
| `GET /api/site-wechat/mini/sites` | 携带 `Authorization: Bearer <token>` 获取已有移动许可的站点。沿用 `/mini/sites/{site}/{alerts\|targets}` 和详情路由。 |
| `GET /api/site-wechat/mini/sites/{site}/cmdb/{section}` | 小程序的设备档案、机柜图和过保消息。可查询 `access`、`devices`、`catalog`、`rack-alerts`。设备列表响应为 `{list, next}`，用 `cursor=next` 获取下一页。 |
| `GET /api/site-wechat/mini/profile` | 返回当前会话的 `username` 和 `displayName`。本地账号使用 GVA 已登记的名称，SSO 账号使用身份中心姓名。 |
| `GET /api/site-wechat/mini/sites/{site}/archives/{category}` | 读取所选站点的巡检报告（`inspection`）、培训服务（`training`）、故障报告（`incident`）。列表支持 `page` 和 `limit`，加 `/{id}` 读取详情和当前附件清单，加 `/{id}/files/{file}` 下载当前附件。 |

登录请求与网页自动交回的凭据各有五分钟有效期。凭据仅可换取一次会话，且必须匹配发起请求的 `ticket` 和配置中的 `miniAppId`。GVA 以 Keycloak 的 `issuer + subject` 识别账号，以 `AppID + OpenID` 识别微信。每个小程序中，一个账号同时可绑定一个微信。换绑前通过账号密码登录解绑原微信。

登录成功页会等待微信桥接就绪，先发送一次性凭据，再返回小程序。SDK 加载延迟时可通过微信原生桥接交回结果。连接或返回超时时，页面提示重试并保留「返回小程序」按钮。

小程序会话有效期为 30 分钟。SSO 账号及其微信会话每次请求检查 Keycloak 账号状态。已注册的账号可以登录和绑定，未获站点许可的账号收到空站点列表。站点及资源查询继续逐次复核移动渠道许可和夜莺业务组权限。已绑定的小程序身份在启动时迁移至 SSO 用户维度。Keycloak Client 的回调为 `{origin}/api/site-wechat/bind/callback`。

预览可在私有 JSON 中设置 `localUserId`，填写已启用的 GVA 系统用户 UUID。账号和密码属于 GVA 的 `sys_users`。小程序的原生表单通过 HTTPS 提交账号密码，由 GVA 核验并签发同一种小程序会话。可同时用 `enableSSO: true` 保留小程序的 SSO 入口。微信绑定使用同一个 GVA 用户 UUID，更换 GVA 本地密码会使该用户的既有小程序会话失效。网页管理后台继续按自己的身份配置登录。

预览把 `siteControlWechatConfig` 保存到实例私有 `identity.json`。`make preview-refresh` 保留相同的实例配置和数据库，并核对小程序登录路由及启用的登录方式。首次创建新实例时，为该域名单独配置 Keycloak 回调、允许的 AppID、登录方式和站点清单。站点清单可先为空，账号仍可登录。

管理员在「客户与站点 → 客户人员」或「站点访问授权」可点击「关联 GVA 用户」，选择所属客户并填写已核验的夜莺用户名。客户人员名册同步至对应站点后，可为该人员开通小程序渠道许可。停用该业务人员会撤销已有站点授权。

管理接口 `GET /api/site-control/wechat/local-account` 返回所选 GVA 用户的用户名、人员关联及站点名册状态。相同路径的 `POST` 接受 `{personId, tenantId, localUsername, active}`。首次关联时省略 `personId`，修改时携带现有人员 ID。接口沿用托管中控管理员权限。

### 夜莺 dev3 只读联调

小程序通过 GVA dev3 查询所选站点，GVA dev3 通过站点渠道访问夜莺 dev3（`modest-wolf`）的独立只读进程。站点授权在 GVA 管理，夜莺对设备、机柜和过保数据逐次检查对应账号的 CMDB 只读 ACL。机柜告警标记额外检查告警菜单和业务组。过保消息沿用小程序已有算法，根据 CMDB 过保日期或原厂保修结束日期显示已过保与 30 天内到期的设备。机房、机柜和设备位置来自夜莺 CMDB。

巡检、培训和故障报告沿用夜莺档案模块的站点内读取权限。读取进程的 `Site.MobileArchiveDataDir` 指向同一夜莺实例的私有档案目录，附件下载需要当前档案和文档版本都有效。

dev3 使用已有的 OpenVPN 固定地址 `10.253.217.11`。公司侧 TCP 转发器位于 OpenVPN 服务端的网络命名空间，只接受 GVA 主机来源并转发到 dev3 的固定隧道地址。证书和请求签名由 GVA 与夜莺端校验。预览使用独立的 Keycloak Client，将 `mobile-sites.json` 作为 `sitesFile`。预览重启从实例的私有 `identity.json` 读取 `siteControlWechatConfig` 并注入配置路径。

## 报警消息

「报警通知 → 报警历史」记录夜莺的 1 级（灾难）和 2 级（严重）故障及恢复。管理员可模糊搜索客户、设备名称、设备标识、设备类型、规则和报警内容，按级别、恢复、阅读状态及触发时间筛选。已读状态供管理员共享。处理记录保存操作人、故障原因、处理说明和后续建议，故障恢复状态随夜莺事件更新。

在「夜莺接入」选择发送站点并生成上报令牌。可选择已登记的业务站点（含无 VPN 的站点），或已关联客户的独立 VPN。管理员向 `POST /api/site-control/alerts/token` 提交 `{ "siteId": "站点 UUID" }`，返回的 `data.token` 仅显示一次。同一自动接入站点的业务 ID 和 VPN ID 共用一把密钥。解绑期间签发的业务站点令牌在重绑后沿用，重新签发时旧令牌失效，两端需同步更新。删除业务站点、客户或关联的 VPN 配置后，相应凭据失效，历史报警保留。

公网和 VPN 使用相同路径。管理员概览中的 `alertPublicOrigin`、`alertVpnOrigin` 分别返回公网 HTTPS 和隧道内报警源地址。VPN HTTP 使用私有 IPv4 与端口并要求站点令牌，机器证书同步仍使用独立 mTLS 入口。旧环境可保留 TLS。`alertVpnEnabled` 表示是否配置专用监听，包含隧道地址直连和私有套接字网桥两种部署。报警列表可搜站点名称和 ID，行内的 `siteName` 是上报时的站点名称，`firstIngress` 和 `lastIngress` 分别记录首次、最近一次接收入口。入口标记由服务端监听器设置，`public` 表示常规 Web 入口，`vpn` 表示报警专用 VPN 监听，`machine` 表示兼容的机器 mTLS 监听。历史记录空值表示未记录。

凭据确定发送站点。请求体中的客户和站点字段、来源 IP 及转发头均不参与授权。证书和密钥同时提交时必须都有效且属于同一站点。自动接入根据明确的安装绑定将 VPN ID 映射到业务站点 ID，独立 VPN 沿用自身 ID。两条线路用同一站点和同一事件标识去重，恢复可以切换线路。旧 VPN ID 下已有的事件继续沿用原记录，不重复生成电话任务。

夜莺「2.0平台推送」的「GVA 站点报警令牌」只填写 43 个字符的原始令牌。GVA 的「复制令牌」直接复制 `data.token`，由夜莺发送时添加 `Bearer ` 前缀。

夜莺原生 Webhook 将单条事件 JSON 对象发送到 `POST /api/site-control/alerts/ingest`，请求头为 `Content-Type: application/json` 和 `Authorization: Bearer <上报密钥>`。也可通过私有 TLS 监听器用已登记的站点代理证书认证。GVA 根据凭据确定客户。

| 字段 | 类型与要求 |
| --- | --- |
| `severity` | 整数。1 为灾难，2 为严重。合法的更高级别事件会被忽略 |
| `rule_name` | 必填的非空字符串，记录报警规则名称 |
| `first_trigger_time` / `trigger_time` | 正整数 Unix 秒。优先读取首次触发时间，未提供时读取 `trigger_time` |
| `incident_id` | 推荐提供 36 字符 UUID。同一次故障的重复通知和恢复通知使用相同 UUID |
| `hash` / `id` | 缺少 `incident_id` 时依次使用非空 `hash`（最多 256 字节）或正整数 `id`，并与首次触发时间一起关联 |
| `is_recovered` | 布尔值，省略时按故障上报处理。恢复通知传 `true` |
| `recover_time` / `last_eval_time` | 恢复通知必需的 Unix 秒。优先读取 `recover_time`，恢复时间应不早于首次触发时间 |
| `target_ident`、`target_note`、`cate`、`trigger_value`、`rule_note` | 可选字符串，分别用于设备标识、设备备注、类别、触发值与规则备注 |
| `annotations` | 可选字符串字典，使用 `summary` 和 `description` 展示报警摘要与详情 |
| `tags_map` / `tags` | 可选字符串字典或 `["device_name=数据库节点","device_type=服务器"]` 形式的字符串数组 |

返回 `204` 表示已接收、已去重或该级别超出接收范围，`400` 表示格式无效，`401` 表示凭据无效，`503` 表示可重新投递。

管理接口使用 GVA 管理员登录会话和托管中控权限。用 `GET /api/site-control/alerts` 分页查询，可传 `q`、`severity`、`status=firing|recovered`、`read=unread|read`、`from`、`to`、`page`、`pageSize`。时间区间包含开始时刻，结束时刻不包含。用 `POST /api/site-control/alerts/read` 提交 `{ "ids": [...] }` 标记已读，用 `POST /api/site-control/alerts/handling` 提交 `id`、`rootCause`、`handling` 和 `followUp` 保存处理记录。

## 报警电话

### 上海线路与号段库

报警策略的 `afterHours.contacts[].dialMode` 及测试拨号的 `dialMode` 支持 `auto`（省略或空值时默认）、`zero`、`direct`。仅 Call123 对大陆手机号码应用上海线路规则。识别 11 位、已有单个前置 0、86、+86，按去除前缀后的手机号同级去重。个人指定优先于七位号段纠正和内置库。自动识别的上海手机直拨，外地手机加一个 0，未识别保留输入并在界面提示核对。其他电话原样发送。原始账号资料不变。

以下接口使用中控管理员权限，均为 `POST /api/site-control/alerts/oncall/` 下的操作。

- `lookup` 接收 `{phone,dialMode}`。号码为空时返回库版本及安装时间，七位查询号段，完整号码返回 `destination`、`area`、`mode`、`corrected`、`prefixed`。测试拨号发送 `expectedDestination`，后端复算不一致则拒绝发起。
- `prefix` 接收七位 `prefix` 及 `area`（上海或外地省市名），空字符串恢复库值。所有客户共享，写入审计，不改个人指定方式。
- `update` 仅在管理员检查更新时从固定的 kurisu994/phone_data 源下载 phone.dat，验证版本、结构和覆盖数量后才安装新版本，失败保留旧库。内置 202502，启动与拨号均无需联网查询。更新不上传号码。
- 正式报警的每轮记录冻结 `dialArea`、`dialMode`、`prefixed`，实际提交的 `dialedPhone` 按呼叫 ID 加密保存在回执中，仅管理员查询时解密。只读角色及测试历史号码继续脱敏，不回填历史数据。

### 菜单和客户接口

`/layout/notifications/history` 和 `/layout/notifications/policies` 分别显示报警历史、报警策略。旧地址跳转到历史页。报警策略仅限中控管理员。获得报警历史菜单与精确查询权限的受限角色只能查看当前派工客户的报警，回调编号不对只读角色展示。查询和保存路径不变。列表只展示已有策略，空列表不展开编辑器。「添加策略」只列出未添加的客户。确认添加即保存一条停用的非工作时间策略，初始为一级空白多选框。若已部署加密初始配置，创建时复制接口参数并按客户重新加密口令。原有空白策略预填初始值，保存后写入。删除后该客户从策略列表移除，可重新添加。

每个客户单独配置 Call123。接口账号对应 `gateway.entid`，接口口令对应 `gatewayPassword`，主叫号码对应 `gateway.callid`。语音内容对应 `gateway.ttscontent`，默认填入 `warn`，允许修改。正式报警和测试拨号共用 Call123 V2 接口 `POST /callmanager/v2/call/internal`。请求头为 `Content-Type: application/json`。请求体中的 `entid`、`passid`、`callid`、`dst`、`ttscontent`、`csid` 和 `callback` 均为字符串，URL 不带查询参数。旧的 `v` 字段已移除。启动时迁移旧供应商路径并重新加密绑定口令，保留已启用策略的版本和待处理报警。测试拨号沿用当前策略草稿，可单独修改，不写回策略。策略和测试拨号表单支持编辑报警接口 `gateway.endpoint`。可填写公网 HTTPS 入口或沿用指定供应商 HTTP 地址。「回调接口 URL」位于账号参数行下方，使用可编辑的链接输入框，去掉复制按钮。客户策略的 `gateway.callback` 保存完整的公网 HTTPS 回调地址，不带账号、查询串或片段，最多 1024 字符。自动报警将该值作为请求体中的 `callback`。测试拨号默认使用策略草稿的地址，可在弹窗单独修改，不写回策略。清空或保留默认值时使用当前环境的地址，前端不将默认域名固定到策略。顶层 `callbackUrl` 由中控根据 `GVA_SITE_ALERT_PUBLIC_ORIGIN`（未设置时使用登录回调配置的 HTTPS 源地址）与固定路径 `/oncall123/callback/companyPhone!notice.act` 生成。旧字段 `gateway.callbackUrl` 仍被忽略。话务平台直接使用 callback，只追加 csid 和 answer 查询参数。自定义入口需自行转发到中控现有的 `GET /oncall123/callback/companyPhone!notice.act`。话务平台沿用 1.0 的 GET 查询格式 `?csid=<本轮编号>&answer=Yes`。每次只回传一个 `answer`，仅接受 `Yes`、`No`、`Answer_Fail`，区分大小写。非法值返回 HTTP 400，不更新回执。回执只按中控生成的编号关联，无需返回 `v`。所有参数直接展示，口令保留掩码。口令加密绑定客户、模式、账号与地址，GET 不返回口令。修改报警接口地址或账号后需重新填写口令。单独修改回调地址沿用已保存的口令。未配置客户独立接口时不能启用或使用中控凭据拨号。

服务端在 HTTP 入口记录 `call123.callback`，包含到达时间、对端与代理报告的 IP、方法、脱敏路径、参数数量、合规的 answer、响应码及判定原因。超时实际写入后另记 `call123.timeout`。两者用 `csidRef` 关联（csid 字符串的 SHA-256 前 16 个十六进制字符）。不记录原始查询串、完整编号、请求体或口令。日志不改变接收规则。

### Call123 非工作时间策略

管理员在「报警通知 → 报警策略」按客户维护。GET `/api/site-control/alerts/oncall` 的 `preview` 兼容字段固定返回 false，`engineers` 仅在管理员策略接口带出用户资料手机号。按 tenantId 分组，已派工且启用的工程师用 engineerId，本客户已启用的员工用 employeeId。启用策略时及每轮呼叫前复查账号状态和归属，拨号时跳过失效人员，记录 contact_inactive，同级全失效则转下一非空级。号码允许单独修改，姓名以用户资料为准，未填号码时按资料补齐，之后按保存的号码呼叫。无账号时支持输入姓名后按回车添加手动联系人。POST 同路径携带 tenantId、version、enabled、afterHours，网关模式由服务端决定。保存将替换该客户原策略并停止未完成任务。所有部署启用客户策略后均实际调用客户接口，不依赖全局模拟开关。升级时将旧模拟策略按客户重新加密口令、保留启停状态并停止旧模拟任务，记录 alert.oncall.migrate 审计。迁移失败的策略在页面提示重新核对口令。旧每周排班单独处理。

`afterHours` 包含工作日 `days`（周一为 1）、当天工作区间 `start` 和 `end`（HH:mm，左闭右开）、`exceptions`（YYYY-MM-DD 映射到 holiday 或 work，优先级高于周规则）、默认恢复等待 `delayMinutes` 和 `delaySeconds`、自定义时段 `delayPeriods`、按级别分组的 `contacts`（level、name、phone，账号可带 engineerId 或 employeeId）。默认继承中控 `calendars` 和周一至周五工作制，客户 exceptions 优先于全国放假补班，全国安排优先于周规则。设置 `ignoreNational` 可关闭继承。当前中控日历按国务院办公厅 [2026 年安排](https://www.beijing.gov.cn/cs/gncs/zcwj/202603/t20260327_4568275.html)及 [2027 年安排](https://chinajob.mohrss.gov.cn/h5/c/2026-11-09/635850.shtml)维护，未收录年份按周规则和手动调整计算，年历提示缺失。新增年份在 `oncall_calendar.go` 更新后自动适用于所有同步客户。首次接收时按北京时间判断，仅非工作时段一级报警进入 delayed。重复上报不延时。恢复、人工处理或策略更新会停止后续拨号，已发送的轮次可以补记结果。

“恢复等待时间”在工作日历与责任工程师之间。默认全天 00:00–23:59 等待 5 分 0 秒，保留旧策略的分钟数。可在 `delayPeriods` 数组新增至多 3 个时段，每项为 `{start, end, delayMinutes, delaySeconds}`，初始等待同为 5 分 0 秒。按北京时间首次接收所在分钟匹配，起止 HH:mm 均含该整分钟，起止相同表示一分钟，结束早于开始表示跨午夜。自定义时段不能重叠。默认时段覆盖其余所有分钟，由界面自动计算，删除后归还。分、秒步进均为 1，秒为 0–59，合计 1 秒至 120 分钟。保存与试算使用同一规则，工作时间和非一级报警仍不拨号。历史记录的 `callDelayMinutes` 和 `callDelaySeconds` 为首次匹配的分、秒分量，缺省分量按 0 处理。队列每秒检查到期任务，恢复或处置后不再拨号。

管理员使用 `POST /api/site-control/alerts/oncall/adjust` 提交 tenantId、version 和 enabled 或 exceptions，两项变更互斥。响应包含 tenantId 和新 version。启停立即生效，禁用取消待拨及后续升级。开启时若表单已修改，使用原有保存接口校验并同时保存草稿。客户日历左列调休、右列调班，各列按日期降序展示，超过四行独立滚动，支持跨月多选，保存时只提交完整日期清单，空对象清除全部调整。仅调整日历不改其他字段，已接收的报警沿用接收时的判定。客户调班（紫色）及客户调休（黄色）优先于法定日历和每周规则，删除调整后自动恢复原规则。

责任工程师每级占一行。点击联系电话可逐个编辑，修改后可恢复账号号码。报警历史对有 `calls` 的真实呼叫显示「已打电话」，旧模拟数据仅显示「模拟记录 · 未实际拨号」。点击标记或详情可查看各级每次呼叫的脱敏号码、发起时间、回执时间、结果及呼叫编号。

报警消息中 `callMode`、`callPeriod`、`callReceivedAt`、`callDelayMinutes` 留存判定信息。work_hours 和 not_critical 仅留档。默认展示一级，按需添加至四级。停用时可留空，启用时至少需要一位有效联系人。空级别跳过，未传 level 的历史数据按原位置编号。同一级账号和电话号码不重复，跨级可重复。同级并拨，一人一轮一个 20 位字符串 `csid`，测试拨号沿用同一规则。前 14 位为编号生成时的北京时间 `YYYYMMDDHHMMSS`，后 6 位为随机大写英文字母。入库主键冲突时最多重新生成 5 次后缀，成功写入后才拨号。话务平台须原样回传编号。仍接受升级前的 15 位数字编号，五分钟期限以数据库中的生成时间为准。提交 HTTP 结果仅留档。第一个有效 Yes 将联系人设为空缺的默认处理人，不设置 handledAt，也不更改故障恢复状态。仅 `Answer_Fail` 表示近期已接听（内部状态为 `answer_fail`），停止升级并展示待跟进，仍允许同级其他人的有效 Yes 补填处理人。No 代表本轮未确认。五分钟内未回调的轮次落库 time_out，视作未接听。同级全部未接或跳过才转下一非空级，末级无人接听为 exhausted。恢复、人工处理及停拨不会重启任务。拨打历史记录每位联系人的 level。详见[网关配置](../../deploy/company-install/README.md#报警电话网关)。

POST `/api/site-control/alerts/oncall/preview` 仅限中控管理员，按草稿 `policy`、北京时间 `at`（YYYY-MM-DD HH:mm）、`severity`、场景 `scenario`（first、second、third、fourth、person、early、mid、exhausted、time_out、answer_fail、unknown，person 用 confirmAt 指定排序后第几位确认，从 1 开始）推演，返回模拟报警。无需真实号码，不入库、不外呼。

管理员在「测试拨号」二次确认后向 `POST /api/site-control/alerts/oncall/test` 提交 tenantId、version（未保存时为 0）、requestId（UUID）、phone 和 confirmRealCall=true。必须传客户接口 gateway，接口地址和接口账号与已保存配置一致时允许沿用口令，否则必须提供 gatewayPassword。测试立即向一个号码发起一轮真实呼叫，包括 dev4，服务商最多拨打五次，不创建报警、不升级。同一客户仅允许一个进行中的测试，相同请求 ID 去重。用同路径 GET 和 tenantId 查最近十条脱敏回执。测试和正式电话共用回执协议，calling 表示等待回调。历史 ok、fail、unknown 仅供展示。

管理员通过 `POST /api/site-control/alerts/oncall/delete` 传 tenantId 和当前 version，删除策略及该客户的独立接口，取消后续拨号。已经提交给服务商的呼叫可能继续，报警、历史回执及审计保留。

### 通用 HTTPS 回调网关

仅兼容既有的每周排班。GET `/api/site-control/alerts/oncall` 返回当前版本，更新存量排班时带上该版本。新建策略必须使用 afterHours。以下为旧排班结构示例。

```json
{
  "tenantId": "77854dcb-5f05-471f-b2d2-babf26c09702",
  "version": 1, "enabled": true, "includeWarnings": false, "timeoutSeconds": 90,
  "shifts": [{
    "days": [1,2,3,4,5,6,7], "start": "00:00", "end": "00:00",
    "contacts": [{"name":"主班","phone":"13800000001"},{"name":"备班","phone":"13800000002"}]
  }]
}
```

- 每客户最多 32 班。按中控首次收到故障时的北京时间选择班次，周一为 1，周日为 7，按开始日计算。起始含、结束不含，结束早于开始即跨天，相同表示连续 24 小时。禁止重叠，空档不补拨。每班 1–5 人，电话号码为 7–15 位数字，可带 + 前缀。确认时限为 30–300 秒。
- 仅新入库的 1 级故障触发，includeWarnings 开启后也处理 2 级。每人按序尝试一次，按 1 确认停止升级。已读不影响电话。保存处理记录、恢复、删除客户或更新排班会停止未完成任务。更换班次时间到达后，已启动的升级沿用原班次。
- 报警列表新增 `callStatus`、`callDue` 及 `calls`。空状态表示不触发；pending 和 waiting 表示待拨与等待确认，callDue 分别表示待拨时间和确认截止时间。confirmed、exhausted、stopped、off_duty、expired、unavailable 分别表示已确认、无人确认、已停止、无人值班、任务过期、网关未配置。每条记录提供 callId、name、maskedPhone、startedAt、updatedAt 和 result。见[外呼与回调协议](../../deploy/company-install/README.md#报警电话网关)。

## 灰度与回退

1. 先在隔离双站点通过登录、业务组权限、单备注并发、各渠道撤权、OpenVPN 断线及重连。预览中的 Keycloak 回调、Web 网关、夜莺 mTLS 和微信渠道各自按试点配置启用。
2. 用实际试点站点证书和客户批准的业务组核验。确认旧账号本地 ID、角色、业务组和历史审计；启用夜莺院内只读宽限时，演练断线和本地应急。
3. 灰度回退时下线受影响站点的远程网关入口，并在 致慧 关闭该站点的小程序和通知，检查现有会话及待发消息。夜莺院内入口、采集和历史业务数据继续由原服务提供。

## 管理客户和 VPN 配置

公司中控管理员在「客户与站点 → VPN 配置」查看 OpenVPN 实例的配置文件和全部在线客户端。配置页可以修改心跳间隔、断线超时和日志级别。保存时写入 `settings.conf` 并请求 OpenVPN 重载，在线客户端会断开并可重新连接。

`GET /site-control/vpn/hub` 返回启用状态、当前配置及在线会话。保存配置时通过 `POST /site-control/vpn/hub` 提交配置版本及三个整数设置，并发修改需要重新读取。每条在线记录包括证书名、地址、连接时间、收发字节数和不透明会话标识。`POST /site-control/vpn/hub/disconnect` 按该标识断开当前会话，证书继续有效。保存和断开操作记入访问审计。

新环境可以在「VPN 配置 → OpenVPN 服务端连接」选择部署时登记的共享服务端并查看在线客户端。`GET /site-control/vpn/hub` 在共享连接模式下另外返回 `connection`，其中 `profiles` 为可选服务端，`selectedId` 为已保存的服务端，`unavailable` 表示该服务端暂时不可读。`POST /site-control/vpn/hub/server` 接受 `{profileId, previousId}`，验证服务端后保存到本环境数据库并记入访问审计。测试失败时保留原选择。共享选项配置了本站签发文件和专属地址段后，`enrollment.managedPool` 表示本环境可分配的 CIDR。管理员可以在同一页面为本环境的客户生成接入码。服务端运行参数仍由原管理实例维护。环境配置见[接入既有服务端](../../deploy/site-vpn/README.md#将新环境接入既有服务端)。

「客户」页显示自动生成的客户 UID、VPN 关联、在线状态和固定隧道地址。原远程站点设置从客户行进入。用 `GET /site-control/vpn/customers` 获取客户 VPN 实时状态。删除客户时 `POST /site-control/tenant/delete` 会重新检查在线会话；已离线或未配置 VPN 的客户可删除，相关离线 VPN、人员、派工及访问授权随客户移除。

在「VPN 配置」选择尚未配置 VPN 的客户，保留固定网段并编辑主机位。配置通过 `POST /site-control/vpn/hub/sites` 登记，关联客户 UID，保存后签发接入码并写入 OpenVPN CCD。历史上未关联客户的配置在 VPN 清单中标识。管理页按证书站点 ID 和固定隧道地址匹配实时会话，定期更新状态、来源地址和连接时间。接入码只可使用一次，有效期为十分钟。 VPN 站点表及筛选下拉同时包含 VPN 专用站点和已分配隧道地址的业务站点。从 VPN 专用站点行删除时，`POST /site-control/vpn/hub/sites/delete` 移除 CCD 和登记记录、断开当前会话、注销待使用接入码及续期令牌，并释放原地址。部署要求 OpenVPN 启用 `ccd-exclusive`，以拒绝该证书重新接入。对由部署登记的业务站点使用「移除 VPN」，保留业务资料并写入持久的 CCD 禁用标记。在线会话的「临时断开」允许客户端使用原凭据重连。夜莺在「系统配置 → 站点设置 → OpenVPN 客户端」粘贴接入码，点击「保存并连接」。自动站点从新码识别中控 HTTPS 地址。纯 VPN 码沿用已绑定的地址，也可在旧码高级设置中填写中控地址。服务端地址、协议和证书由 GVA 在配对时返回，客户端私钥在站点生成。
