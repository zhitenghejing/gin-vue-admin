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

## 更新和检查

- 新增或移除站点时，同步更新公司侧和 GVA 的注册表，再运行 `prepare.py` 并滚动更新 GVA。GVA 在启动时加载注册表，OpenVPN 在新连接握手时读取 CCD。调整监听地址、隧道网段或防火墙端口时，用 Compose 重启 hub，给现有站点留出重连窗口。
- 停用某个客户的远程入口时，先在 GVA 撤销对应站点 Web 授权，再从连接注册表移除该站点并重建 CCD。证书失效按 VPN CA 的吊销流程更新 `crl.pem`，并断开该站点现有的 VPN 连接。CRL 和 CCD 作用在连接校验上，已有连接需要另行终止。
- 在 GVA「访问审计」按站点查看 `vpn.enroll`、`vpn.renew`。对应的「关联 ID」是 VPN 证书的十六进制序列号，供查找并吊销本站曾签发的证书。
- 用 `docker compose ... logs openvpn` 检查公司接入日志，用 `docker compose ... exec openvpn cat /run/openvpn-status.log` 核对证书名称和分配的虚拟地址。再从站点网关使用正式信任链和客户端证书请求夜莺 `/site/v17/health`，期望返回 `204`。在 GVA 检查授权同步，再用工程师账号进入夜莺原有界面。演练站点连接服务断开和重连，核对该站点的远程入口和院内访问。
- 离线环境先在允许拉取基础镜像的主机执行 `docker compose build`，用 `docker save` 和 `docker load` 转移镜像。实际部署用 `docker compose ... up -d --no-build`，可用 `GVA_SITE_VPN_IMAGE` 选择已校验的镜像标签。

[OpenVPN 2.6 配置手册](https://openvpn.net/community-docs/community-articles/openvpn-2-6-manual/) · [Docker 主机网络说明](https://docs.docker.com/engine/network/drivers/host/)
