# 公司中控安装

同一个安装入口交付嵌入式致慧、HTTPS 网关和 PostgreSQL。可同时部署共享 Keycloak，也可接入已有 Keycloak。致慧和 Keycloak 各自运行，新建模式为两端分别建库和保留数据卷。

## 新建共享 Keycloak

1. 把 `company.env.example` 复制到源码之外，填写致慧和 Keycloak 的固定 HTTPS 域名、证书文件、致慧管理网段和首个公司管理员账号。两个域名指向公司网关。客户浏览器和夜莺后端需要可达认证域名。
2. 从仓库运行下列命令。安装器生成并保存独立数据库凭据，只读挂载登录主题，默认给致慧客户端启用 `gva-console` 机柜主题，并为首个管理员绑定身份和准入。

   ```bash
   python3 deploy/company-install/install.py --env-file /path/to/company.env
   ```

3. 打开致慧 HTTPS 地址，使用安装目录私有 `credentials.json` 中的 `GVA_INITIAL_ADMIN_PASSWORD` 首次登录，并按提示修改临时密码。新建 Realm 关闭邮箱验证。首个管理员拥有超级管理员角色 `888`、中控准入，以及本实例已启用的管理菜单和数据权限。

全新安装默认使用 `GVA_IDENTITY_CONSOLE_AUTH_MODE=password`，致慧客户端只使用密码登录。需要二次认证的安装可设为 `mfa`，新建 Keycloak 时会要求密码和 TOTP。安装目录会记录所选模式，重跑时沿用该模式。旧版本安装记录按原有的 `mfa` 模式读取。

公司安装器默认启用托管中控。公司账号须处于启用状态且有中控准入，当前会话选择「超级管理员」角色 `888` 时可管理客户、站点、派工、访问审计和报警消息。无需另填用户 ID。若要将操作限于指定账号，可显式填写 `GVA_SITE_CONTROL_ADMIN_USER_IDS`，例如 `1,12`。已有的显式名单优先。角色权限不替代站点访问审批，管理员本人的工程师访问须由其他管理员开通或续期。

`KEYCLOAK_MODE=new` 时，安装器同时检查并挂载 `gva-console` 和 `nightingale-ops` 及其深浅色背景。更新任一主题后再次执行安装命令，主题文件摘要变化会触发 Compose 重建 Keycloak 容器以刷新缓存，数据库卷和客户端标识保持不变。主题目录应随部署文件一同保留。

## 联动夜莺站点

1. 为客户站点分配独立的 LAN 登录客户端和 HTTPS 根地址。在安装配置里填写 `NIGHTINGALE_LAN_CLIENTS=site-a-lan=https://a.example.org,site-b-lan=https://b.example.org`。安装器为每项配置授权码流程、PKCE、`nightingale-ops` 主题、本站根地址及精确的 `/callback` 回调。未登记的客户端及 Realm 的全局主题保持原样。
2. 将私有状态目录下各自的 `nightingale-<客户端ID>.json` 中的参数安全填入对应站点「系统配置 → 单点登录 → OIDC」。文件含客户端密钥，只交付给对应站点。远程访问网关和夜莺远程回调另用独立客户端。
3. 为名册和网关同步，在安装配置中填写 `GVA_SITE_CONTROL_TLS_BIND`（宿主机的具体 IPv4 地址和端口，建议使用 VPN 地址），以及 `GVA_SITE_CONTROL_TLS_CERT_FILE`、`GVA_SITE_CONTROL_TLS_KEY_FILE`、`GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE`。安装器会只读挂载证书并发布指定端口。四项都留空时不发布机器端口，只填部分时停止安装。
4. 在「托管中控 → 客户与站点」登记站点与证书指纹，按[开通顺序](../../aiDoc/frontend-backend/site-control.md#开通顺序)配置站点和网关。两端确认就绪后，新开工程师 Web 授权默认采用夜莺本地分配。已有授权续期沿用原模式。

## 接入已有 Keycloak

在配置中选择 `KEYCLOAK_MODE=existing`，填写共享 Realm 的 `KC_ISSUER`、有管理权限的短期令牌文件，以及要绑定的已启用公司账号。用 `KEYCLOAK_BROWSER_FLOW` 指定该 Realm 中供致慧客户端使用的浏览器流程。默认密码模式要求流程在 LoA 1 执行账号密码验证，安装器会在致慧客户端配置对应的 ACR。选用 `mfa` 时，提供要求二次验证的流程及 Realm 已配置的 LoA 2 或更高 ACR。使用同一安装命令。

需要单独访问管理 API 时，`KEYCLOAK_ADMIN_URL` 用于安装器，`GVA_IDENTITY_DIRECTORY_BASE_URL` 用于致慧的后台目录操作。

安装前，在外部 Keycloak 挂载[致慧登录主题](../keycloak/SHARED.md#致慧预览登录主题)和所需的夜莺主题。安装器会为新建的致慧客户端选择 `gva-console`，为登记的夜莺客户端选择 `nightingale-ops`。首次登记或新增站点需要有效的管理令牌。重跑时可复用本机已保存、与当前站点及 issuer 一致的客户端配置。外部服务的主题更新与缓存刷新由其管理员负责。

## 运行边界

- 使用指定的 `GVA_IMAGE` 时，可传 `--prebuilt` 跳过源码镜像构建。镜像须包含内嵌致慧和随镜像交付的 `gva-identity` 初始化程序。
- 致慧 HTTPS 入口只允许配置的管理网段。签名退出通知使用独立的 POST 路由。Keycloak 公开域名只转发业务 Realm、资源和发现路径，管理接口通过独立访问路径使用。
- 用相同配置重跑安装命令会继续使用同一数据卷和凭据。更换 issuer 或实例域名时，应先迁移现有身份映射、回调和退出地址。
- 运行期的致慧安装配置通过只读挂载提供。通过安装入口维护该配置。
- 备份应包含致慧与 Keycloak 的 PostgreSQL 数据、致慧上传卷和私有安装状态目录。状态目录包含 JWT 签名密钥、令牌加密密钥及 OIDC 客户端凭据。
- 夜莺仍由各客户站点独立部署。工程师远程入口、VPN 和站点双向 TLS 按[托管中控部署说明](../../aiDoc/frontend-backend/site-control.md)接入。

## 报警电话网关

GVA 收到[夜莺报警 Webhook](../site-vpn/README.md#接入-gva-报警消息)后查找客户值班表。公众号通知通道保持独立。客户策略启用并保存后即使用真实电话接口，包括预览部署。无需额外打开全局外呼开关。可选私有配置文件由 `GVA_ONCALL_CONFIG` 指向，重启 GVA 生效。

### Call123 异步回执

在「报警通知 → 报警策略」添加客户后，单独填写接口账号、接口口令、主叫号码和语音内容，分别映射到 entid、passid、callid 和 ttscontent。口令加密绑定客户、模式、账号和地址。全局 Call123 文件可提供额外的 HTTPS 入口，不能提供客户凭据。原来依赖全局账号的客户需在策略中单独配置后重新启用。

```json
{
  "provider": "call123",
  "endpoint": "https://voice.example.org/callmanager/v2/call/internal"
}
```

填写无查询参数的 HTTPS 入口。既定供应商 HTTP 地址仅限 `http://usk-k5.call123.net:9103/callmanager/v2/call/internal`。HTTP 请求体仍是明文，请保护链路，避免记录请求体。启动时自动迁移旧路径 `/callmanager/call!internal` 并按新地址重新加密口令，保留客户账号、主叫号码、语音内容、启停状态和已有待处理任务。旧模板在读取时转换路径。

自动报警和测试拨号都发送 `POST`，使用 `Content-Type: application/json`。正文只包含七个字符串字段。除上述四个客户参数外，`dst` 为被叫号码，`csid` 为本轮生成的 20 位字符串（北京时间 `YYYYMMDDHHMMSS` 加 6 位随机大写英文字母），`callback` 默认为本环境的完整 HTTPS 回调地址，例如 `https://api.example.org/oncall123/callback/companyPhone!notice.act`。旧平台 ID 和模板固定编号不再发送。每位工程师每轮只提交一次，话务平台负责最多五次拨号。提交 HTTP 响应只记入历史，无论是否收到 2xx 均不重发。

话务平台须原样回传完整编号，保留字母大小写。升级前的 15 位数字编号仍按原五分钟时限处理。若同一秒发生编号冲突，中控在拨号前最多重新生成五次后缀。

可在安装配置中设置 `GVA_SITE_ALERT_PUBLIC_ORIGIN=https://api.example.org`，复用公网报警域名。与管理域名分开时，安装器使用同一 HTTPS 端口和证书，证书须覆盖两个域名。独立报警域名仅转发报警上报和电话回调。已有自定义网关应在原 API 站点新增精确回调规则，保留原有其他业务路由。未设置时使用中控 HTTPS 域名。

在客户策略中编辑「回调接口 URL」并保存，可单独指定公网 HTTPS 地址，不带账号、查询串或片段。清空即恢复本环境默认地址。测试拨号可以临时改写，不会修改已保存的策略。修改回调地址无需重填口令。

话务平台直接请求 callback，只追加查询参数。若曾手动保存仅含目录的旧地址，请清空以恢复默认值，或填入完整接口地址。GVA 仍只接收 `GET /oncall123/callback/companyPhone!notice.act?csid=<本轮编号>&answer=Yes`。修改请求参数不会注册新路由。使用自定义域名或路径时，需将回执转发至本环境的上述接口。升级会移除原回调 key，已登记带 key 地址的线路需改用新地址。禁止记录完整 URL、查询串或将回调地址转发到其他环境。该回调依靠有效编号关联请求，不能鉴别发送方。安装器为固定路径单独放行 GET，其他管理路径继续受网段限制。自定义网关需要将该精确路径和原始查询串转发给 GVA，建议仅允许话务平台出口 IP。先用隔离账号确认能原样返回编号、正确分流 1.0、测试与生产环境，且接受 HTTP 200 和正文 ok。GVA 不会修改服务商配置。修改请求地址或接口账号需要重新输入口令。

排查回执时，在 GVA 的 info 日志搜索 `call123.callback` 和 `call123.timeout`。用完整编号字符串的 SHA-256 前 16 个十六进制字符匹配 `csidRef`。前者记录到达 GVA 的请求及处理结果，包括路径或方法错误。后者表示数据库已写入超时。若仅有超时记录，请核查话务平台发送日志及入口代理，代理拦截的请求无法在 GVA 中看到。代理报告的 IP 仅供排查。

- Yes 表示按 1，首位有效确认者填入空缺的处理人。No 表示本轮未确认。每次只发送一个 `answer` 值，严格区分大小写。仅 `Answer_Fail` 表示近 10 分钟接听过，停止升级，保留未按键的事实。其他写法返回 HTTP 400，不更新回执。
- 自 csid 落库起五分钟内接收首个有效状态。相同结果幂等，冲突返回 409 并审计，参数错误返回 400，未知编号返回 404。满五分钟返回 410，仍在等待的记录写入 time_out，既有结果保持原值。
- 同级全部 No、time_out 或失效才升至下一非空级，最多四级。后台每秒清理超时，重启后继续。恢复或人工处理后仅记录未结束的轮次，服务商已收到的重拨无法取消。话务系统仅返回每轮结果时，历史不推测内部尝试次数与时间。

非工作时间的一级报警按首次接收时的北京时间匹配“恢复等待时间”。默认全天等待 5 分 0 秒，可添加三个不重叠的时段，各自设置 1 秒至 120 分钟。起止分钟均包含在内，支持跨午夜，其余时间自动使用默认值。等待期间收到恢复消息或人工处理即取消待拨任务。旧策略保留原等待分钟数。

可选的 `GVA_ONCALL_TEMPLATE` 指向仅服务账号可读的加密初始配置文件。使用本实例身份服务的 `SealSiteGateway` 加密包含 endpoint、entid、passid、callid 和 ttscontent 的 JSON 对象，绑定标识为 `oncall:customer-template:v1`。预览使用实例私有目录的 `oncall-customer-template.sealed`。新增停用策略时复制初始配置。已有空白策略打开时预填，保存前不参与自动拨号。已保存的客户配置与初始文件独立，测试拨号带入当前客户表单的值。不要把密钥或口令放入项目。

**升级后，已启用的客户策略会对符合条件的新报警真实外呼，可能产生费用。** 启动时将原有模拟策略的口令按客户重新加密，保留原启停状态，不重拨旧报警。迁移失败时页面提示核对接口并重新填写口令。旧的 `oncall-preview.json` 不再生效。请在升级前核对客户的工作时段和联系人。仅「策略试算」不外呼，「测试拨号」经确认后会真实拨打指定号码。

### 通用 HTTPS 回调网关

使用可播放语音、采集 DTMF 按键并回调 GVA 的 HTTPS 网关。

1. 在公司安装目录 `$COMPANY_STATE_DIR/gva/oncall.json` 创建仅服务账号可读的配置文件。以下为占位示例。分别用 `openssl rand -hex 32` 生成两个独立密钥，并将它们配置到网关。密钥为 32–256 个可见 ASCII 字符，不含空格。
2. 在安装环境中设置 `GVA_ONCALL_CONFIG=/app/config/oncall.json` 并重新创建 GVA 容器。直接启动后端时使用实际文件路径。两个 URL 均使用 HTTPS，无用户信息、查询参数或片段。回调走中控正常 API 入口，需确保网关能从获准的网络访问该地址。保持中控管理入口的网段限制。
3. 在「报警通知 → 报警策略」选择客户，先在隔离测试网关验证排班、主班未接、备班按 1 和故障恢复，再启用生产排班。配置错误或缺失时无法启用新排班，现有报警仍入库。要停用并取消待拨任务，先在页面停用并保存，再移除网关配置。

```json
{
  "endpoint": "https://voice.example.org/v1/calls",
  "token": "<外呼请求密钥>",
  "callbackUrl": "https://gva.example.org/api/site-control/alerts/oncall/callback",
  "callbackToken": "<回调密钥>"
}
```

### GVA 发起外呼

GVA 向 `endpoint` 发送 JSON POST，带 `Authorization: Bearer <token>` 和 `Idempotency-Key: <callId>`。网关按 callId 去重，将 message 作为纯文本播报，在 10 秒内以 2xx 表示已受理。GVA 不跟随重定向。非 2xx 或请求失败会触发升级，包括响应超时，网关应尽快应答以避免同时呼叫多人。建议网关按号设置频率和费用上限。不同故障会独立发起电话。

```json
{
  "alertId": "3ba31032-7ed9-4868-9cbe-0558db16c274",
  "callId": "be4050ea-7218-4843-aa53-3678bda8db66",
  "phone": "13800000001",
  "message": "示例医院，磁盘空间不足。请按 1 确认接单。",
  "callbackUrl": "https://gva.example.org/api/site-control/alerts/oncall/callback",
  "timeoutSeconds": 90,
  "confirmKey": "1"
}
```

### 网关回调

网关向预先核对过的 `callbackUrl` 发送 JSON POST，带 `Authorization: Bearer <callbackToken>`。原样返回 alertId 和 callId。按 1 时在挂断前立即回调以下事件，确认后不再发送挂断事件。

```json
{"alertId":"3ba31032-7ed9-4868-9cbe-0558db16c274","callId":"be4050ea-7218-4843-aa53-3678bda8db66","event":"dtmf","digit":"1"}
```

- `answered` 表示接通，仍需按键确认。未接听、忙线、失败和未确认挂断分别用 `no_answer`、`busy`、`failed` 和 `hangup`，无需 digit。这些事件结束本次尝试并安排下一位。
- 从 GVA 发起该次呼叫开始计时，网关应在 timeoutSeconds 内结束呼叫。超时未确认自动升级。回调返回 204 表示已处理或已忽略过期、重复、非当前呼叫的事件。400 表示参数无效，401 表示鉴权失败，503 可在时限内重试。
- GVA 每秒检查到期任务，每个实例最多并发 8 个网关请求。先记录呼叫尝试再请求网关。进程在此期间中断时，重启后按超时升级，不重复拨打该次号码。待拨时间逾期超过 15 分钟时不再补拨。已提交给网关的通话无法由 GVA 撤回。
