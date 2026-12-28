# 后台统一身份契约

启用条件：`identity.enabled=true`，配置校验通过，首次登录自动建立 Keycloak `issuer + sub` 与本地业务用户的映射（既有管理员可显式绑定以保留原权限）。微信小程序暂不实施。

所有普通 JSON 响应沿用 `{code,data,msg}`。认证失败 HTTP 401，暂不可用 503，刷新并发窗口 409，认证入口限流 429。OIDC 登录/回调返回 302，属于协议跳转。

| 接口 | 凭据 | 结果 |
|---|---|---|
| GET /admin/auth/options | 无 | enabled、loginUrl、accountUrl；不包含密钥 |
| GET /admin/auth/login | 无 | 创建浏览器绑定的 state/nonce/PKCE 事务，跳转 Keycloak。空闲退出后传 `reauth=1` 要求重新认证 |
| GET /admin/auth/switch-account | 当前浏览器的 Keycloak 会话 | 用户在失败页主动选择切换时前往 Keycloak 退出端点，由 Keycloak 确认退出，完成后返回预先登记的 致慧 登录入口 |
| GET /admin/auth/callback | code、state、事务 Cookie | 消费事务，首次登录按配置创建用户/映射/默认角色，设置刷新 Cookie，返回固定前端地址 |
| POST /admin/auth/refresh | HttpOnly 刷新 Cookie + 精确 Origin | data.token、expiresAt（毫秒）、user；不返回 refreshToken |
| GET /admin/auth/me | x-token | data.user |
| POST /admin/auth/logout | x-token | 撤销平台会话、清除刷新 Cookie，返回 data.logoutUrl |
| POST /admin/auth/backchannel-logout | 表单 logout_token | 验证签名/事件/受众/重放后幂等撤销会话 |
| POST /user/bindIdentity | x-token + 对应 Casbin 权限 | JSON userId、subject；显式绑定已有用户 |

表内路径为后端路由；外部 `/api` 前缀由同源代理处理。前端通过统一 request 封装请求；初始化时读取 options，启用后清除旧 localStorage/Cookie 凭据，Access Token 仅驻留内存。页面刷新使用 HttpOnly Cookie 恢复，401 时最多刷新并重试一次。并发刷新合并，409 短暂退避。令牌过期不弹窗。续期遇到网络超时、限流或服务暂不可用时保留当前页面和登录状态，本次操作返回失败，后续请求可再次续期。续期返回 401、重试后仍为 409 或使用新令牌重试仍为 401 时，直接进入重新登录页。同一会话只退出一次。

### 中控网页空闲退出

- 访问令牌有效期最多 5 分钟。平台会话从登录起最长 8 小时，连续空闲 30 分钟失效。平台会话与当前刷新凭据共用到期时间，普通接口和被动刷新均不推迟这个时间。
- 刷新响应另含 `sessionId`、`idleRemainingMs` 和 `sessionRemainingMs`，分别标识当前平台会话、实际剩余有效期和距绝对上限的毫秒数。页面初始化按服务端剩余时间恢复计时，同一会话的标签页共享最近操作时间。
- 页面监听可信点击、按键、输入、滚轮、按住指针拖动和触摸手势。切回标签、脚本滚动、自动轮询均不算操作。仅有操作时才合并上报，连续操作约每分钟一次，隐藏页面时提交待上报的最后操作。只记录时间，不采集输入内容。
- 初始化完成后刷新携带 `X-Session-ID`，仅操作上报额外携带 `X-Activity-Age-Ms`（距操作的毫秒数，范围 0 至 1799999）。服务端先验证 Cookie、来源、会话及期限，再按接收时间减去操作年龄计算续期。参数无效返回 400，会话不匹配返回 409，过期凭据返回 401。旧页面无法通过轮询延长会话。
- 到期后自动离开业务页面，唤醒时先检查期限。重新登录使用 OIDC `prompt=login`，避免后台轮询留下的统一登录状态直接进入中控。

保留旧角色/菜单接口与响应。角色切换更新服务端会话的当前角色并返回新令牌；旧角色令牌失效。新的后台会话不读取 x-token Cookie，身份从验证后的 Gin 上下文获取。

完整运行及迁移方式见 [Keycloak 本地实施说明](../../deploy/keycloak/README.md)。

局域网开发：`development-http-host` 显式允许一个私有 IP 使用 HTTP；前端监听由 `VITE_LISTEN_HOST` 控制。切换同一 realm 的 issuer 主机名时，通过 `cmd/identity --previous-issuer` 校验 subject 并迁移绑定，旧会话撤销。

浏览器 Keycloak 入口统一为平台 origin 下的 `/keycloak/`；Vite 反代至服务器 `127.0.0.1:18080` 并去掉路径前缀，保留原 Host。Keycloak hostname 使用带 `/keycloak` 的完整公开 URL，使 issuer、Cookie 和资源路径一致。identity 模式固定端口，避免静默换端口。

自动建档默认角色配置：`identity.auto-provision=true`、`identity.default-authority-id=999001`。CLI `--init-login-role` 初始化仅含欢迎页和个人信息读取的角色；欢迎页组件 `view/identity/welcome.vue`。关闭自动建档且无映射时返回明确 403；默认角色不可用返回明确 503。已有映射不重置本地角色。

## 内部账号删除

删除后台用户会解除本地身份绑定、收回准入、角色和站点授权，清理本地小程序绑定与会话。保留共享 Keycloak 账号和启用状态。解除关联后不再自动建档，管理员可显式重新绑定。编辑用户时的停用操作仍会同步停用统一身份。
