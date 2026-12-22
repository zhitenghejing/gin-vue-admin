# 业务需求索引

## Active

- [客户站点与员工管理](active/customer-record-management.md)覆盖独立删除、保留审计、自动查询员工状态、简化开户、分渠道授权影响确认、员工 Web 逐人选组与范围复核、批量新增、重新授权、就近解绑微信和 Keycloak 专属资源清理。

- [夜莺客户站点自动接入](active/automatic-site-onboarding.md)覆盖一次性配对、同机续签、站点授权、OIDC 默认登录主题、院内受限网络登录与远程网关。

- [Keycloak 集中身份管理](active/keycloak-identity.md)：共享 HTTPS Keycloak、后台统一身份、首个超级管理员、旧库角色名称升级和密码登录默认值、首次登录自动映射及失败后切换账号。
- [V1.7 托管中控与四端访问](active/v17-site-access.md)覆盖默认管理员权限、站点证书接入、客户派工、夜莺本地分配 Web 权限、授权就绪诊断、微信渠道和独立 OpenVPN 站点接入。
- [致慧云端外观](active/zhiteng-console-appearance.md)覆盖夜莺「致慧平台」登录主题、两端页头对齐与三个服务选项的明暗对比、产品命名、当前预览与新部署默认挂载的深浅色机柜登录主题、登录页名称与 Logo 尺寸、找回密码入口位置、固定羽化效果、全站旧蓝色清理、退出过渡期间保持后台主题、致腾图标、账号水印与上游推广入口清理，以及将页面底部两处框架标识移到「关于我们」。
- [基于 OpenVPN 的报警推送](active/openvpn-alert-push.md)：站点夜莺业务告警经 OpenVPN 送达公司侧，沿用公众号投递与权限复核。
- [GVA 报警消息](active/nightingale-alert-messages.md)：一级菜单，通过公网 HTTPS 或 VPN 隧道 HTTP 接收夜莺 1、2 级故障及恢复，复用自动接入站点，支持容器网桥、跨线路去重和夜莺「2.0平台推送」令牌复制。
- [【wh】报警电话功能](active/alert-phone.md)由中控按排班发起 HTTPS 外呼，支持未接升级和按键确认，含整体 OnCall 流程设计。
- [小程序经 OpenVPN 读取夜莺](active/miniapp-vpn.md)覆盖人员关联、内部用户和客户员工微信绑定查询及解绑、授权前检查站点渠道开关、站点数据访问，以及重新部署时保留和验证小程序接入。

- [分支 OpenVPN 服务端管理](active/openvpn-hub-management.md)覆盖服务配置、在线客户端、站点签发，以及新环境接入既有服务端和配置专属签发地址段。

## Done

- [右侧抽屉与后台续期](done/drawer-width-and-identity-refresh.md)记录后台抽屉的响应式宽度、续期重试和认证提示。

- [预览局域网与固定公网入口](done/preview-network-access.md)：独立 LAN 网关、命名/临时公网、生命周期联动及重新授权后的固定域名验证。

- [清理 lint 并继续隔离预览](done/lint-and-worktree-previews.md)：lint 纳入门禁，独立回环实例与版本核验、生命周期和故障恢复；页面验收按用户要求跳过。

- [统一开发工具链与验证入口](done/unified-development-workflow.md)：固定工具链、冻结安装与本地/Hook/Paseo/CI 共用门禁。

- [Go 内嵌前端发行模式](done/embedded-web.md)：可选 embedweb 构建、Go 入口分流与发行验证。
- [QA H19/H20 中控用户动作与快捷导航](done/qa-h19-h20-console-actions.md)：已实现动作/目标授权、角色分配隔离和导航清单过滤，排除 H83。


- [QA H16/H17 受限角色入口](done/qa-h16-h17-delegation.md)：R05 本人客户三项业务与 R02 有效派工报警只读，保留操作员边界。
