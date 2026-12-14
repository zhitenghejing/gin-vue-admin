# 业务需求索引

## Active

- [夜莺客户站点自动接入](active/automatic-site-onboarding.md)覆盖一次性配对、同机续签、站点授权、院内受限网络登录与远程网关。

- [Keycloak 集中身份管理](active/keycloak-identity.md)：共享 HTTPS Keycloak、隔离 preview、后台统一身份、首次登录自动映射及失败后切换账号。
- [V1.7 托管中控与四端访问](active/v17-site-access.md)：客户、站点、工程师访问、微信渠道、夜莺业务权限及独立 OpenVPN 站点接入。
- [致慧云端外观](active/zhiteng-console-appearance.md)覆盖产品命名、登录后主题、布局、致腾图标、账号水印与上游推广入口清理，以及版权标识的保留条件。
- [基于 OpenVPN 的报警推送](active/openvpn-alert-push.md)：站点夜莺业务告警经 OpenVPN 送达公司侧，沿用公众号投递与权限复核。
- [GVA 报警消息](active/nightingale-alert-messages.md)：一级菜单，接收夜莺 1、2 级故障及恢复，按客户查询和处理。
- [小程序经 OpenVPN 读取夜莺](active/miniapp-vpn.md)：人员关联、站点数据访问，以及重新部署时保留和验证小程序接入。

- [分支 OpenVPN 服务端管理](active/openvpn-hub-management.md)覆盖服务配置、在线客户端、站点签发，以及新环境接入既有服务端和配置专属签发地址段。

## Done

- [右侧抽屉与后台续期](done/drawer-width-and-identity-refresh.md)记录后台抽屉的响应式宽度、续期重试和认证提示。

- [预览局域网与固定公网入口](done/preview-network-access.md)：独立 LAN 网关、命名/临时公网、生命周期联动及重新授权后的固定域名验证。

- [清理 lint 并继续隔离预览](done/lint-and-worktree-previews.md)：lint 纳入门禁，独立回环实例与版本核验、生命周期和故障恢复；页面验收按用户要求跳过。

- [统一开发工具链与验证入口](done/unified-development-workflow.md)：固定工具链、冻结安装与本地/Hook/Paseo/CI 共用门禁。

- [Go 内嵌前端发行模式](done/embedded-web.md)：可选 embedweb 构建、Go 入口分流与发行验证。
