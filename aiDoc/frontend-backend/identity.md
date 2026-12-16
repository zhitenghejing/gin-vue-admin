# 后台统一身份契约

启用条件：`identity.enabled=true`，配置校验通过，首次登录自动建立 Keycloak `issuer + sub` 与本地业务用户的映射（既有管理员可显式绑定以保留原权限）。微信小程序暂不实施。

所有普通 JSON 响应沿用 `{code,data,msg}`。认证失败 HTTP 401，暂不可用 503，刷新并发窗口 409，认证入口限流 429。OIDC 登录/回调返回 302，属于协议跳转。

| 接口 | 凭据 | 结果 |
|---|---|---|
| GET /admin/auth/options | 无 | enabled、loginUrl、accountUrl；不包含密钥 |
| GET /admin/auth/login | 无 | 创建浏览器绑定的 state/nonce/PKCE 事务，跳转 Keycloak |
| GET /admin/auth/switch-account | 当前浏览器的 Keycloak 会话 | 用户在失败页主动选择切换时前往 Keycloak 退出端点，由 Keycloak 确认退出，完成后返回预先登记的 致慧 登录入口 |
| GET /admin/auth/callback | code、state、事务 Cookie | 消费事务，首次登录按配置创建用户/映射/默认角色，设置刷新 Cookie，返回固定前端地址 |
| POST /admin/auth/refresh | HttpOnly 刷新 Cookie + 精确 Origin | data.token、expiresAt（毫秒）、user；不返回 refreshToken |
| GET /admin/auth/me | x-token | data.user |
| POST /admin/auth/logout | x-token | 撤销平台会话、清除刷新 Cookie，返回 data.logoutUrl |
| POST /admin/auth/backchannel-logout | 表单 logout_token | 验证签名/事件/受众/重放后幂等撤销会话 |
| POST /user/bindIdentity | x-token + 对应 Casbin 权限 | JSON userId、subject；显式绑定已有用户 |

表内路径为后端路由；外部 `/api` 前缀由同源代理处理。前端通过统一 request 封装请求；初始化时读取 options，启用后清除旧 localStorage/Cookie 凭据，Access Token 仅驻留内存。页面刷新使用 HttpOnly Cookie 恢复，401 时最多刷新并重试一次。并发刷新合并，409 短暂退避，失败后清理本地状态。

保留旧角色/菜单接口与响应。角色切换更新服务端会话的当前角色并返回新令牌；旧角色令牌失效。新的后台会话不读取 x-token Cookie，身份从验证后的 Gin 上下文获取。

完整运行及迁移方式见 [Keycloak 本地实施说明](../../deploy/keycloak/README.md)。

局域网开发：`development-http-host` 显式允许一个私有 IP 使用 HTTP；前端监听由 `VITE_LISTEN_HOST` 控制。切换同一 realm 的 issuer 主机名时，通过 `cmd/identity --previous-issuer` 校验 subject 并迁移绑定，旧会话撤销。

浏览器 Keycloak 入口统一为平台 origin 下的 `/keycloak/`；Vite 反代至服务器 `127.0.0.1:18080` 并去掉路径前缀，保留原 Host。Keycloak hostname 使用带 `/keycloak` 的完整公开 URL，使 issuer、Cookie 和资源路径一致。identity 模式固定端口，避免静默换端口。

自动建档默认角色配置：`identity.auto-provision=true`、`identity.default-authority-id=999001`。CLI `--init-login-role` 初始化仅含欢迎页和个人信息读取的角色；欢迎页组件 `view/identity/welcome.vue`。关闭自动建档且无映射时返回明确 403；默认角色不可用返回明确 503。已有映射不重置本地角色。

## 内部账号删除

删除后台用户会解除本地身份绑定、收回准入、角色和站点授权，清理本地小程序绑定与会话。保留共享 Keycloak 账号和启用状态。解除关联后不再自动建档，管理员可显式重新绑定。编辑用户时的停用操作仍会同步停用统一身份。
