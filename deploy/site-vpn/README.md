# 公司侧 OpenVPN 接入

OpenVPN 服务端与致慧、Keycloak 和站点网关分别运行。本部署使用专用 Linux 接入主机，站点网关与 OpenVPN 同机并共享主机网络，网关可直接访问每个客户的固定 VPN 地址。医院侧的连接服务主动连接公司 VPN 端点，以固定 TCP 端口转发到本站夜莺的 mTLS 入口。[站点网关配置](../../server/cmd/site-access-gateway/README.md)

## 自动接入与独立网络空间

院端只发起出站连接。先完成下方 OpenVPN 初始化并启用 `managedSubnet`、`managedCCDDir`。每个环境独占 VPN 地址池或显式分配受限子池，固定隧道 IP 与普通院内 IP 独立。中控启用 Keycloak、公司准入、受管 VPN 签发和机器入口，按[客户站点说明](../../aiDoc/frontend-backend/site-control.md#自动接入客户站点)登记站点。手动配置继续使用独立的站点网关。

### 中控参数

设置 `GVA_SITE_AUTOMATION_CONFIG` 指向权限为 0600 的绝对路径 JSON。签发还需 `GVA_SITE_CONTROL_TLS_CLIENT_CA_KEY_FILE`。机器入口证书须由对应 CA 签发且覆盖两个中控地址的主机名。VPN CA 和机器 CA 分别保管。

```json
{
  "publicDomain": "sites.example.test",
  "gatewayListen": "127.0.0.1:30447",
  "controlOrigin": "https://gva.example.test:30445",
  "gatewayControlOrigin": "https://127.0.0.1:30445",
  "ingressPort": 8443,
  "vpnSocket": "/srv/gva-site-bridge/run/vpn.sock",
  "bridgeControlPort": 30445,
  "bridgeIssuerPort": 30446
}
```

- `gatewayControlOrigin` 必须精确指向 `GVA_SITE_CONTROL_TLS_BIND`。优先使用固定的 VPN 机器入口地址访问 `controlOrigin`，TLS 始终校验原主机名。使用组织私有 OIDC 根时可配置绝对路径 `oidcRootCaFile`。
- 在公司侧 HTTPS 终结服务按站点域名转发至 `gatewayListen`，保留原始 Host。为中控生成的每个 `n9e-<站点 UUID 去掉连字符>.<publicDomain>` 配置公网 DNS 与 HTTPS 证书。未登记、未配对或证书过期的域名返回 404。已配对的网关每次请求仍复核授权。若 GVA 可直接到达 VPN 地址和受控入口，则省略 `vpnSocket` 与两个 `bridge` 端口，并独立提供可达的控制和统一登录上游。
- worktree 预览将私有文件绝对路径放入 `identity.json` 的 `siteControlAutomationConfig`，随后运行 `make preview-refresh`。命名隧道保留中控精确主机名，再将已指向该隧道的子域名交给回环网关。预览工具不会创建 DNS 记录。验收检查拒绝未知 Host 且桥接套接字可用。
- 若预览主机连接统一登录时偶发 TLS 握手中断，可选用该实例独立的回环代理。在私有 `network.json` 写入 `"identityRelay": true`，并把该文件及 `identity.json` 的 `httpsProxy` 设为相同的 `http://127.0.0.1:<未占用的高位端口>`。运行 `make preview-refresh` 后代理仅允许该预览和登录域名的 443 端口，首个 TLS 响应字节到达前最多尝试三次握手，不重发应用数据。代理随 `make preview-stop` 停止，不修改共享认证服务。调整端口前先停止该预览。
- 使用可信的 UTC 时钟。续期窗口为到期前 14 天。本站根有效期为 5 年，最后 90 天内安排新码配对和终端换根。移除绑定会撤销本站授权。停机回退前备份数据库、身份加密密钥、证书及 CCD，保留旧手动站点原配置。

### 独立 Docker 网桥

以下步骤针对新建的独立 OpenVPN 实例。沿用 `compose.preview.yaml` 的管理目录与环境变量，并在运行 `prepare.py` 时额外传入 `--control-port 30445 --issuer-port 30446`。该配置只允许来自专用隧道、目标为 VPN 网关的两个 TCP 端口。调整端口时同时更新 `bridgeControlPort`、`bridgeIssuerPort` 和 Compose 对应参数。已有站点须按原登记保留 CCD，升级前核对存量连接，避免覆盖运行中的 VPN 规则。

```bash
export GVA_SITE_BRIDGE_DIR=/srv/gva-site-bridge
export GVA_SITE_BRIDGE_UID="$(id -u)"
export GVA_SITE_BRIDGE_GID="$(id -g)"
export GVA_SITE_BRIDGE_SUBNET=10.253.17.0/24
install -d -m 0700 "$GVA_SITE_BRIDGE_DIR/bin" "$GVA_SITE_BRIDGE_DIR/run"
(cd server && CGO_ENABLED=0 go build -trimpath -o "$GVA_SITE_BRIDGE_DIR/bin/site-vpn-bridge" ./cmd/site-vpn-bridge)
docker compose -f deploy/site-vpn/compose.preview.yaml -f deploy/site-vpn/compose.bridge.yaml up -d --build
```

桥接服务以 GVA 的非特权 UID 运行，只共享 OpenVPN 网络空间和私有套接字目录。GVA 只经 `vpn.sock` 拨号已分配的站点 IP 与固定 mTLS 端口。反向连接分别通过 `control.sock` 与 `issuer.sock`，后者只允许既定统一登录域名的 TLS SNI。全部 TLS 端到端校验，桥接服务不挂载私钥、数据库或 Docker 控制接口。

### 院端与验证

使用新版标准离线包后，院端管理员只需打开夜莺「系统配置 → 站点设置 → OpenVPN 客户端」，粘贴「客户站点」签发的新码，点击「保存并连接」。已有纯 VPN 的客户也在原机完成这一步。保留原状态目录，勿删除连接。标准配对无需编辑院端 `.env` 或重启服务。纯 VPN 码继续使用旧格式。

中控从已配置的 HTTPS 管理登录回调地址提取对外地址，不能使用浏览器传入的 Host 或私有机器入口作为签发依据。部署时核对该地址可访问 `/api/site-vpn/enroll` 和 `/api/site-vpn/renew`。接入码只提供连接、证书和同步参数。夜莺登录需在中控「客户站点 → SSO 配置」复制本站 TOML，粘贴至夜莺「单点登录管理 → OIDC」并保存。使用旧版单回调 TOML 时请重新生成。网关注册、站点同步及网关探测不会启用单点登录。启用桥接时，固定目标由 `managedSubnet` 的首个可用地址与桥接端口生成，本例为 `10.253.17.1:30445` 和 `10.253.17.1:30446`。在「接入详情 → 自动下发的连接参数」核对。未启用桥接时，院端须能直接访问中控机器入口和统一登录服务。

标准离线包通过容器内部的 `app:9443` 提供夜莺入口。自建预览环境须由部署方提供相应的私有转发。院内无互联网的终端使用统一登录还需院方安排专用 LAN IP、内网解析和信任根。VPN 拨号地址、站点公网域名、院内解析与终端信任均需在实际网络中单独验收。

## 初始化

1. 选择医院获准访问的公司 VPN 域名、协议及端口。示例使用 UDP 1194。如果部署选用低于 1024 的监听端口，按主机策略为 VPN 服务加 `NET_BIND_SERVICE`。选择与公司和各医院现有地址均无冲突的专用 RFC 1918 隧道网段，前缀长度在 `/16` 至 `/29` 之间。服务端地址是网段第一个可用地址，每站点分配一个固定的其余可用地址。客户侧只需出站访问公司 VPN 端点和相应的 HTTPS 入口。
2. 为 OpenVPN 准备专用 CA、服务器证书、服务器私钥和有效的 CRL。服务器证书使用 `serverAuth` 用途，证书名称与 `serverName` 保持一致。VPN CA 的签发私钥交给致慧的站点 VPN 签发配置单独保护。公司 hub 的只读目录包含 `ca.crt`、`server.crt`、`server.key`、`crl.pem`。如果启用 `tlsCryptKeyFile`，同一控制通道密钥还需放在该目录的 `tls-crypt.key`。该目录由 root 拥有，设置 `0700`。私钥和控制通道密钥设置 `0600`。
3. 手动接入在致慧「客户与站点」登记站点并沿用现有 mTLS 证书配置。自动接入按上节开启受管签发。准备 `GVA_SITE_VPN_CONFIG` 指向的私有 JSON，使用站点自身的 UUID 作为 `sites` 的键。这里的 CA 证书和私钥路径是致慧进程内可见的路径。

```json
{
  "remoteHost": "vpn.example.com",
  "remotePort": 1194,
  "protocol": "udp",
  "serverName": "vpn.example.com",
  "caCertFile": "/private/gva-vpn/ca.crt",
  "caKeyFile": "/private/gva-vpn/ca.key",
  "sites": {"4e8e601e-627c-40dd-806e-738c2d7f30ad": "10.253.17.10"}
}
```

4. 在接入主机上，从该注册表生成服务端配置和 CCD，再启动独立容器。`--bind` 可指定主机上的 IPv4 地址，默认监听所有 IPv4 接口。公司边界防火墙仅允许医院出站链路访问指定接入端口。

```bash
sudo python3 deploy/site-vpn/prepare.py \
  --config /private/gva-site-vpn.json \
  --subnet 10.253.17.0/24 \
  --output /srv/gva-site-vpn

sudo GVA_SITE_VPN_HUB_DIR=/srv/gva-site-vpn \
  docker compose -f deploy/site-vpn/compose.yaml up -d --build
```

`prepare.py` 只读注册表，生成 `server.conf`、`site-port` 和每站点一个 `ccd/<siteId>`。OpenVPN 依据证书身份读取该固定地址。生成器拒绝重复或越界地址。默认夜莺隧道端口为 `8443`。如需用 `--site-port` 调整，需同步调整站点连接服务监听端口与站点网关上游。

启动脚本原子加载 `inet gva_site_vpn` 防火墙表，只作用于专用 `tun-gva-site` 接口。规则允许公司主机访问指定夜莺 TCP 端口及其回包，阻断经隧道进入主机的新连接和站点间转发。主机已有的默认拒绝策略仍需要明确允许相应的连接。服务容器只添加 `NET_ADMIN` 并挂载 `/dev/net/tun`。主机需支持 nftables 和 TUN，同一主机只运行一个此配置的 hub。

5. 为各站点配置网关的 `nightingale.origin`，例如 `https://site-a-vpn.example.com:8443`。公司内部 DNS 将该名称解析到 `10.253.17.10`。夜莺证书的 SAN 与该名称匹配，网关使用该站点的独立 mTLS 证书访问上游。站点网关须运行在该 Linux 主机上，或使用同机容器的 host 网络模式。完成站点配对后，网关健康探测和授权同步共同决定致慧是否开放远程入口。

## 通过 VPN 接收站点业务告警

报警消息 Webhook 的 HTTP 配置见下方「接入 GVA 报警消息」。本节的公众号事件使用独立的机器证书通道，不能发往 HTTP 端口。两者并用时，将公众号事件发往已有的机器 mTLS 入口（如 30445），保留 9444 给报警消息。

### 兼容原有公众号事件 mTLS 监听

1. 在同一 Linux 接入主机运行 GVA。容器部署时让 GVA 使用主机网络。重新运行上面的 `prepare.py` 命令，加上 `--alert-port 9444`。重启 hub，以应用仅面向隧道内公司地址及该 TCP 端口的防火墙规则。公司主机已有的默认拒绝策略也需允许该流量。
2. 确认 `tun-gva-site` 已持有公司侧隧道地址，再使用 `GVA_SITE_ALERT_VPN_BIND=10.253.17.1:9444` 启动 GVA。监听器使用现有 `GVA_SITE_CONTROL_TLS_CERT_FILE`、`GVA_SITE_CONTROL_TLS_KEY_FILE` 和 `GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE`。公众号投递使用 `POST /api/site-control/agent/events`。服务端证书继续匹配夜莺 `[Center.SiteAccess].ControlOrigin` 的主机名。
3. 在站点连接服务设置 `N9E_SITE_VPN_ALERT_PORT=9444`，在夜莺的 `[Center.SiteAccess]` 启用 `AlertPush = true` 并设置 `AlertPushSocket = "/run/n9e-site-vpn/alerts.sock"`。GVA 的站点通知许可和公众号设置沿用[微信渠道开通流程](../../aiDoc/frontend-backend/site-control.md#开通微信端)。
4. 用试点告警确认 GVA 公众号投递记录和授权用户的实际收件。断开 VPN 后触发另一条告警，确认 GVA 暂未收件、院内原有通知照常发送。十分钟内恢复连接并验证待发告警补送。测试未获通知许可的用户和关闭通知的站点，确认均无公众号投递。

回退时关闭受影响站点的公众号投递和夜莺的 `AlertPush`，移除该站点的连接器告警端口。所有站点都停用后，可以移除 GVA 的告警监听配置，省略 `--alert-port` 重新生成配置并重启 hub。

### 接入 GVA 报警消息

每个发送站点在 GVA「报警消息 → 夜莺接入」生成独立令牌。两条线路均接受 `POST /api/site-control/alerts/ingest`，用同一站点密钥和同一 incident_id 即可切换线路。未关联 VPN 的业务站点可直接从公网入口上报。

- 公网示例为 `https://gva.example.com/api/site-control/alerts/ingest`。显示域名默认取中控登录回调的 HTTPS 源，可用 `GVA_SITE_ALERT_PUBLIC_ORIGIN=https://gva.example.com` 指定。反向代理应向 GVA 转发 Authorization 请求头。
- 隧道示例为 `http://10.253.17.1:9444/api/site-control/alerts/ingest`。在 hub 使用 `--alert-port 9444` 并限制流量仅来自隧道。中控直接监听时设置 `GVA_SITE_ALERT_VPN_BIND=10.253.17.1:9444` 和 `GVA_SITE_ALERT_VPN_ORIGIN=http://10.253.17.1:9444`。HTTP 源地址必须与隧道私有 IPv4 和端口一致。公网只用 HTTPS。两个 ORIGIN 均不含路径，单独设置 ORIGIN 不会开启监听。
- VPN HTTP 入口只接收报警上报，使用站点令牌认证，不需要站点证书。夜莺发送进程需要有到隧道网关的路由，请避免让 HTTP 请求经过代理。原有未设置 VPN ORIGIN 或使用 HTTPS 的环境保留 TLS 模式。切勿用共享出口 IP、站点名称、设备 IP 或请求头中的站点 ID 作为身份。两个凭据冲突会返回 401。

#### OpenVPN 在独立容器中时

使用上文的 Docker 网桥时，隧道 IP 位于 OpenVPN 容器内。保留控制端口和登录端口，同时给 `prepare.py` 传入 `--alert-port 9444`，设置 `GVA_SITE_BRIDGE_ALERT_PORT=9444` 并更新桥接二进制和服务。GVA 设置 `GVA_SITE_ALERT_VPN_BIND=unix:/srv/gva-site-bridge/run/alerts.sock`，该目录须为 GVA 与网桥共享的私有目录（0700）。网桥只在隧道网关地址接收分配范围内的连接，将 HTTP 请求转发至私有套接字。保持上述 HTTP ORIGIN，网桥和中控的端口与协议配置须一致。

worktree 预览可在私有 `identity.json` 配置 `siteControlMachineTLS`、`siteControlVPNHub`、`siteControlAutomationConfig`，另加 `"siteControlAlertVPN":{"socket":"/srv/gva-site-bridge/run/alerts.sock","origin":"http://10.253.17.1:9444"}`。验证时从站点 VPN 侧上报，并核对页面的最近入口。已有站点的环境需先核对固定地址、登记和证书，避免地址重复分配。

#### 夜莺发送配置

使用夜莺「2.0平台推送」时，将公网或 VPN 地址填入「GVA 报警接收地址」，将「复制令牌」得到的 43 个字符直接粘贴到「GVA 站点报警令牌」。夜莺发送时自动添加 `Bearer ` 前缀。旧版 GVA 复制的值需去掉开头的 `Bearer `（含空格），无需重新签发。

手动配置通用 Webhook 时需要填写完整的 Authorization 值。夜莺可启用原生单事件 Webhook，例如在负责发送的 Nightingale 告警进程配置中使用以下设置。隧道接入时，发送进程须能通过 OpenVPN 到达公司服务端的隧道地址。站点已使用全局 Webhook 时，可在对应的报警规则通知流程增加同样的 JSON 回调。

```toml
[Alert.Alerting.GlobalWebhook]
Enable = true
Url = "http://10.253.17.1:9444/api/site-control/alerts/ingest"
Headers = ["Authorization", "Bearer <GVA 生成的本站密钥>"]
Timeout = 10
SkipVerify = false
```

在夜莺规则中启用恢复通知。用试点规则分别触发和恢复一条 1 或 2 级报警，确认同一条记录显示恢复时间。已有 `/api/site-control/agent/events` 公众号投递接口继续要求已验证的站点代理证书。

## 更新和检查

- 新增或移除站点时，同步更新公司侧和致慧的注册表，再运行 `prepare.py` 并滚动更新致慧。致慧在启动时加载注册表，OpenVPN 在新连接握手时读取 CCD。调整监听地址、隧道网段或防火墙端口时，用 Compose 重启 hub，给现有站点留出重连窗口。
- 停用某个客户的远程入口时，先在致慧撤销对应站点 Web 授权，再从连接注册表移除该站点并重建 CCD。证书失效按 VPN CA 的吊销流程更新 `crl.pem`，并断开该站点现有的 VPN 连接。CRL 和 CCD 作用在连接校验上，已有连接需要另行终止。
- 在致慧「访问审计」按站点查看 `vpn.enroll`、`vpn.renew`。对应的「关联 ID」是 VPN 证书的十六进制序列号，供查找并吊销本站曾签发的证书。
- 用 `docker compose ... logs openvpn` 检查公司接入日志，用 `docker compose ... exec openvpn cat /run/openvpn-status.log` 核对证书名称和分配的虚拟地址。再从站点网关使用正式信任链和客户端证书请求夜莺 `/site/v17/health`，期望返回 `204`。在致慧检查授权同步，再用工程师账号进入夜莺原有界面。演练站点连接服务断开和重连，核对该站点的远程入口和院内访问。
- 离线环境先在允许拉取基础镜像的主机执行 `docker compose build`，用 `docker save` 和 `docker load` 转移镜像。实际部署用 `docker compose ... up -d --no-build`，可用 `GVA_SITE_VPN_IMAGE` 选择已校验的镜像标签。

[OpenVPN 2.6 配置手册](https://openvpn.net/community-docs/community-articles/openvpn-2-6-manual/) · [Docker 主机网络说明](https://docs.docker.com/engine/network/drivers/host/)

## 分支预览的 VPN 服务端管理

`compose.preview.yaml` 在独立容器网络中运行 OpenVPN。为每个分支使用各自的 Compose 项目名、TUN 网段、UDP 端口、CA 和配置目录。先用 `prepare.py` 生成该实例配置，按实例的管理组设置 hub 目录可读，然后另建一个同组、模式为 `2770` 的管理目录。初始化其中的 `settings.conf`，内容为两行 `keepalive 10 60` 和 `verb 3`，文件权限为 `0640`。

启动预览容器时，设置 `GVA_SITE_VPN_HUB_DIR`、`GVA_SITE_VPN_HUB_CONTROL`、`GVA_SITE_VPN_PREVIEW_GID`、`GVA_SITE_VPN_PREVIEW_HOST` 和 `GVA_SITE_VPN_PREVIEW_PORT`。该 UDP 端口也须匹配注册表的 `remotePort`。使用独立项目名运行 `docker compose -p <项目名> -f deploy/site-vpn/compose.preview.yaml up -d --build`。

将同一管理目录的绝对路径传给 GVA 的 `GVA_SITE_VPN_HUB_CONTROL`。使用 worktree 预览时，可在实例私有 `identity.json` 设置 `siteControlVPNHub.controlDir` 和可选的 `siteControlVPNHub.enrollmentFile`。管理套接字通过共享目录提供，仅限该组访问。分支 VPN 证书与公司 VPN 独立。

### 将新环境接入既有服务端

在同一 Linux 主机运行新 GVA，或在该主机上将 OpenVPN 的管理目录只读挂载到 GVA 容器并为 GVA 进程配置管理组权限。该目录包含 `management.sock` 和 `settings.conf`。在 GVA 可读的私有文件中登记允许连接的服务端，例如：

```json
[
  {
    "id": "company-vpn",
    "label": "公司 OpenVPN",
    "remoteHost": "vpn.example.com",
    "remotePort": 1194,
    "protocol": "udp",
    "controlDir": "/run/company-vpn-control"
  }
]
```

设置 `GVA_SITE_VPN_SERVER_PROFILES` 为该文件的绝对路径。worktree 预览也可以在私有 `identity.json` 设置 `siteControlVPNHub.profilesFile`。重启 GVA 后，在「托管中控 → 客户与站点 → VPN 配置 → OpenVPN 服务端连接」选择服务端并点击「测试并连接」。GVA 通过 Unix 管理套接字验证连接，成功后将选择保存在本环境数据库。`remoteHost`、`remotePort`、`protocol` 用于显示站点拨号地址，管理连接使用 `controlDir`，无需开放 TCP 管理端口。

共享连接可以查看在线客户端和运行配置。服务端重载和任意客户端的断开由已有管理实例处理。共享连接配置与本地 `GVA_SITE_VPN_HUB_CONTROL`、`GVA_SITE_VPN_CONFIG` 分开启用。

如需在新环境中签发本站接入码，为其中一个服务端选项增加 `enrollmentFile`，指向 GVA 可读的私有 VPN 注册表。注册表的服务端地址、端口和协议应与该选项相同，使用现有 VPN CA，设置与服务端相同的 `managedSubnet` 和 `managedCCDDir`，并以 `managedPool` 登记专属 CIDR，例如 `10.253.17.192/27`。共享登记的 `sites` 保持为空。GVA 进程需有写入 CCD 的权限。

签发前须在同一 VPN 服务的其他签发环境实际限制地址分配，确保 `managedPool` 互不重叠，且避开既有静态和动态地址。CCD 继续使用完整 `managedSubnet` 的掩码。新环境选择该服务端后，可在「新建 VPN 配置」给本环境的客户分配地址并获取 10 分钟有效的单次接入码，夜莺从签发该接入码的 GVA 域名领取证书。

### 在页面登记 VPN 站点

在 GVA 的 VPN 注册表配置中设置 `managedSubnet` 和 `managedCCDDir`。前者应与 OpenVPN 生成时的 `--subnet` 完全一致，后者是 GVA 进程可写的绝对路径，对应 OpenVPN 已使用的 `ccd` 目录。OpenVPN 进程须能读取该目录和组可读的 CCD 文件。若 GVA 也在容器中运行，只需为它挂载 CCD 目录及原有签发配置所需的文件。

启用后，GVA 管理员可以为尚未配置 VPN 的客户选择固定隧道地址的主机位并填写备注。生成接入码时 GVA 写入站点 CCD。OpenVPN 在该客户端连接时读取新条目，新站点接入无需重载服务。重新运行 `prepare.py` 会保留 GVA 写入的 CCD 并拒绝与现存地址冲突的静态配置。备份 VPN 注册表、CCD 目录和 GVA 数据库时一并保留此类站点数据。
