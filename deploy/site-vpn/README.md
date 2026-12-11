# 公司侧 OpenVPN 接入

OpenVPN 服务端与 GVA、Keycloak 和站点网关分别运行。本部署使用专用 Linux 接入主机，站点网关与 OpenVPN 同机并共享主机网络，网关可直接访问每个客户的固定 VPN 地址。医院侧的连接服务主动连接公司 VPN 端点，以固定 TCP 端口转发到本站夜莺的 mTLS 入口。[站点网关配置](../../server/cmd/site-access-gateway/README.md)

## 初始化

1. 选择医院获准访问的公司 VPN 域名、协议及端口。示例使用 UDP 1194。如果部署选用低于 1024 的监听端口，按主机策略为 VPN 服务加 `NET_BIND_SERVICE`。选择与公司和各医院现有地址均无冲突的专用 RFC 1918 隧道网段，前缀长度在 `/16` 至 `/29` 之间。服务端地址是网段第一个可用地址，每站点分配一个固定的其余可用地址。客户侧只需出站访问公司 VPN 端点和相应的 HTTPS 入口。
2. 为 OpenVPN 准备专用 CA、服务器证书、服务器私钥和有效的 CRL。服务器证书使用 `serverAuth` 用途，证书名称与 `serverName` 保持一致。VPN CA 的签发私钥交给 GVA 的站点 VPN 签发配置单独保护。公司 hub 的只读目录包含 `ca.crt`、`server.crt`、`server.key`、`crl.pem`。如果启用 `tlsCryptKeyFile`，同一控制通道密钥还需放在该目录的 `tls-crypt.key`。该目录由 root 拥有，设置 `0700`。私钥和控制通道密钥设置 `0600`。
3. 在 GVA「客户与站点」登记站点，沿用现有 GVA 和夜莺 mTLS 证书配置。准备 `GVA_SITE_VPN_CONFIG` 指向的私有 JSON，使用站点自身的 UUID 作为 `sites` 的键。这里的 CA 证书和私钥路径是 GVA 进程内可见的路径。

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

5. 为各站点配置网关的 `nightingale.origin`，例如 `https://site-a-vpn.example.com:8443`。公司内部 DNS 将该名称解析到 `10.253.17.10`。夜莺证书的 SAN 与该名称匹配，网关使用该站点的独立 mTLS 证书访问上游。站点网关须运行在该 Linux 主机上，或使用同机容器的 host 网络模式。完成站点配对后，网关健康探测和授权同步共同决定 GVA 是否开放远程入口。

## 通过 VPN 接收站点业务告警

1. 在同一 Linux 接入主机运行 GVA。容器部署时让 GVA 使用主机网络。重新运行上面的 `prepare.py` 命令，加上 `--alert-port 9444`。重启 hub，以应用仅面向隧道内公司地址及该 TCP 端口的防火墙规则。公司主机已有的默认拒绝策略也需允许该流量。
2. 确认 `tun-gva-site` 已持有公司侧隧道地址，再使用 `GVA_SITE_ALERT_VPN_BIND=10.253.17.1:9444` 启动 GVA。监听器使用现有 `GVA_SITE_CONTROL_TLS_CERT_FILE`、`GVA_SITE_CONTROL_TLS_KEY_FILE` 和 `GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE`。公众号投递使用 `POST /api/site-control/agent/events`。服务端证书继续匹配夜莺 `[Center.SiteAccess].ControlOrigin` 的主机名。
3. 在站点连接服务设置 `N9E_SITE_VPN_ALERT_PORT=9444`，在夜莺的 `[Center.SiteAccess]` 启用 `AlertPush = true` 并设置 `AlertPushSocket = "/run/n9e-site-vpn/alerts.sock"`。GVA 的站点通知许可和公众号设置沿用[微信渠道开通流程](../../aiDoc/frontend-backend/site-control.md#开通微信端)。
4. 用试点告警确认 GVA 公众号投递记录和授权用户的实际收件。断开 VPN 后触发另一条告警，确认 GVA 暂未收件、院内原有通知照常发送。十分钟内恢复连接并验证待发告警补送。测试未获通知许可的用户和关闭通知的站点，确认均无公众号投递。

回退时关闭受影响站点的公众号投递和夜莺的 `AlertPush`，移除该站点的连接器告警端口。所有站点都停用后，可以移除 GVA 的告警监听配置，省略 `--alert-port` 重新生成配置并重启 hub。

### 接入 GVA 报警消息

GVA 的私有告警监听器也接受 `POST /api/site-control/alerts/ingest`。在 GVA「报警消息 → 夜莺接入」为客户的 VPN 配置生成密钥。夜莺可启用原生单事件 Webhook，例如在负责发送的 Nightingale 告警进程配置中使用以下设置。隧道接入时，发送进程须能通过 OpenVPN 到达公司服务端的隧道地址。示例域名应解析到该地址，并匹配服务端证书。站点已使用全局 Webhook 时，可在对应的报警规则通知流程增加同样的 JSON 回调。

```toml
[Alert.Alerting.GlobalWebhook]
Enable = true
Url = "https://alerts.example.com:9444/api/site-control/alerts/ingest"
Headers = ["Authorization", "Bearer <GVA 生成的本站密钥>"]
Timeout = 10
SkipVerify = false
```

在夜莺规则中启用恢复通知。用试点规则分别触发和恢复一条 1 或 2 级报警，确认同一条记录显示恢复时间。已有 `/api/site-control/agent/events` 公众号投递接口继续要求已验证的站点代理证书。

## 更新和检查

- 新增或移除站点时，同步更新公司侧和 GVA 的注册表，再运行 `prepare.py` 并滚动更新 GVA。GVA 在启动时加载注册表，OpenVPN 在新连接握手时读取 CCD。调整监听地址、隧道网段或防火墙端口时，用 Compose 重启 hub，给现有站点留出重连窗口。
- 停用某个客户的远程入口时，先在 GVA 撤销对应站点 Web 授权，再从连接注册表移除该站点并重建 CCD。证书失效按 VPN CA 的吊销流程更新 `crl.pem`，并断开该站点现有的 VPN 连接。CRL 和 CCD 作用在连接校验上，已有连接需要另行终止。
- 在 GVA「访问审计」按站点查看 `vpn.enroll`、`vpn.renew`。对应的「关联 ID」是 VPN 证书的十六进制序列号，供查找并吊销本站曾签发的证书。
- 用 `docker compose ... logs openvpn` 检查公司接入日志，用 `docker compose ... exec openvpn cat /run/openvpn-status.log` 核对证书名称和分配的虚拟地址。再从站点网关使用正式信任链和客户端证书请求夜莺 `/site/v17/health`，期望返回 `204`。在 GVA 检查授权同步，再用工程师账号进入夜莺原有界面。演练站点连接服务断开和重连，核对该站点的远程入口和院内访问。
- 离线环境先在允许拉取基础镜像的主机执行 `docker compose build`，用 `docker save` 和 `docker load` 转移镜像。实际部署用 `docker compose ... up -d --no-build`，可用 `GVA_SITE_VPN_IMAGE` 选择已校验的镜像标签。

[OpenVPN 2.6 配置手册](https://openvpn.net/community-docs/community-articles/openvpn-2-6-manual/) · [Docker 主机网络说明](https://docs.docker.com/engine/network/drivers/host/)

## 分支预览的 VPN 服务端管理

`compose.preview.yaml` 在独立容器网络中运行 OpenVPN。为每个分支使用各自的 Compose 项目名、TUN 网段、UDP 端口、CA 和配置目录。先用 `prepare.py` 生成该实例配置，按实例的管理组设置 hub 目录可读，然后另建一个同组、模式为 `2770` 的管理目录。初始化其中的 `settings.conf`，内容为两行 `keepalive 10 60` 和 `verb 3`，文件权限为 `0640`。

启动预览容器时，设置 `GVA_SITE_VPN_HUB_DIR`、`GVA_SITE_VPN_HUB_CONTROL`、`GVA_SITE_VPN_PREVIEW_GID`、`GVA_SITE_VPN_PREVIEW_HOST` 和 `GVA_SITE_VPN_PREVIEW_PORT`。该 UDP 端口也须匹配注册表的 `remotePort`。使用独立项目名运行 `docker compose -p <项目名> -f deploy/site-vpn/compose.preview.yaml up -d --build`。

将同一管理目录的绝对路径传给 GVA 的 `GVA_SITE_VPN_HUB_CONTROL`。使用 worktree 预览时，可在实例私有 `identity.json` 设置 `siteControlVPNHub.controlDir` 和可选的 `siteControlVPNHub.enrollmentFile`。管理套接字通过共享目录提供，仅限该组访问。分支 VPN 证书与公司 VPN 独立。

### 在页面登记 VPN 站点

在 GVA 的 VPN 注册表配置中设置 `managedSubnet` 和 `managedCCDDir`。前者应与 OpenVPN 生成时的 `--subnet` 完全一致，后者是 GVA 进程可写的绝对路径，对应 OpenVPN 已使用的 `ccd` 目录。OpenVPN 进程须能读取该目录和组可读的 CCD 文件。若 GVA 也在容器中运行，只需为它挂载 CCD 目录及原有签发配置所需的文件。

启用后，GVA 管理员可以为尚未配置 VPN 的客户选择固定隧道地址的主机位并填写备注。生成接入码时 GVA 写入站点 CCD。OpenVPN 在该客户端连接时读取新条目，新站点接入无需重载服务。重新运行 `prepare.py` 会保留 GVA 写入的 CCD 并拒绝与现存地址冲突的静态配置。备份 VPN 注册表、CCD 目录和 GVA 数据库时一并保留此类站点数据。
