# 夜莺远程 Web 入口

使用「自动接入」的站点由 GVA 内置网关根据配对登记和证书轮换自动加载。部署时参见[自动接入与独立网络空间](../../../deploy/site-vpn/README.md#自动接入与独立网络空间)。以下独立进程用于沿用手动配置的站点。

从 `server/` 执行 `go build -o site-access-gateway ./cmd/site-access-gateway`。每个实例使用独立配置并绑定一个固定 HTTPS 站点。用 `site-access-gateway -config /private/site-gateway.json` 启动。配置权限为 `0600`。

```json
{
  "listen": "127.0.0.1:9443",
  "certificateFile": "/private/browser.crt",
  "keyFile": "/private/browser.key",
  "gateway": {
    "siteId": "SITE_ID_FROM_CONTROL",
    "origin": "https://remote-site.example.org",
    "issuer": "https://identity.example.org/realms/ops",
    "clientId": "remote-web-site-id",
    "clientSecret": "OIDC_CLIENT_SECRET",
    "requiredACR": "mfa",
    "maxMFAAgeSeconds": 600,
    "signingKey": "UNPADDED_BASE64URL_SITE_SIGNING_KEY",
    "control": {
      "origin": "https://control-machine.example.org",
      "rootCAFile": "/private/control-ca.crt",
      "certificateFile": "/private/control-client.crt",
      "keyFile": "/private/control-client.key"
    },
    "nightingale": {
      "origin": "https://night-site.private:8443",
      "rootCAFile": "/private/night-ca.crt",
      "certificateFile": "/private/night-client.crt",
      "keyFile": "/private/night-client.key"
    }
  }
}
```

在 Keycloak 中为网关登记仅允许授权码的机密客户端及精确回调 `/access/callback`，要求 S256。将 `requiredACR` 对应到实际包含 MFA 的认证级别，其有效期应符合配置的新鲜度。网关检查签名令牌的 `acr` 和 `auth_time`。使用自定义客户端 scope 时保留会发出 `auth_time` 的映射（Keycloak 26.8 的内置 `basic` scope）。夜莺使用另一个客户端及同一站点源下的 `/site/v17/callback`。远程跳转使用 `prompt=none` 复用当前 Keycloak 会话。需要重新认证时提示从中控重新登录。

`control` 指向校验客户端证书的中控机器入口。`nightingale` 通过 OpenVPN 指向客户受控入口，夜莺使用站点配置的 CA 验证客户端证书。中控与夜莺的访问凭证独立签发，轮换时更新对应的信任配置。`signingKey` 是 Web 渠道在该站点独用的至少 32 字节随机密钥，编码为无填充 base64url，配置到网关和对应夜莺实例。`rootCAFile` 留空时使用系统信任。测试 Keycloak 使用专用 CA 时可配置 `oidcRootCAFile`。

公众接入层保持外部 Host 和 HTTPS，固定转发到实例的 TLS 网关。授权启动及 OIDC 回调含临时值，入口访问日志只记录路径，不记录查询字符串或 Cookie。远程入口对每次请求复核致慧授权，并每 10 秒从隧道内通过 mTLS 探测站点，将结果汇报中控。实例重启后工程师需要从致慧重新进入，浏览器会话只保存在该网关进程中。

本地分配模式下，夜莺逐项校验功能和数据权限。网关对已开启的流式响应及设备终端继续复核发起时的致慧授权。撤权、会话到期或中控不可用时关闭连接。对外反向代理应保留设备终端所需的 WebSocket 升级请求，按需要关闭流式响应缓冲。
