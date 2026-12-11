# 公司中控安装

同一个安装入口交付嵌入式致慧、HTTPS 网关和 PostgreSQL。可同时部署共享 Keycloak，也可接入已有 Keycloak。致慧和 Keycloak 各自运行，新建模式为两端分别建库和保留数据卷。

## 新建共享 Keycloak

1. 把 `company.env.example` 复制到源码之外，填写致慧和 Keycloak 的固定 HTTPS 域名、证书文件、致慧管理网段和首个公司管理员账号。两个域名指向公司网关。客户浏览器和夜莺后端需要可达认证域名。
2. 从仓库运行下列命令。安装器生成并保存独立数据库凭据，创建带统一登录主题的致慧客户端，初始化致慧数据并为首个管理员绑定身份和准入。

   ```bash
   python3 deploy/company-install/install.py --env-file /path/to/company.env
   ```

3. 打开致慧 HTTPS 地址，使用安装目录私有 `credentials.json` 中的 `GVA_INITIAL_ADMIN_PASSWORD` 首次登录。新建 Realm 关闭邮箱验证。致慧客户端使用密码和 TOTP 对应的 `company-mfa` 认证等级，首登按 Keycloak 提示配置第二因素并修改临时密码。

## 接入已有 Keycloak

在配置中选择 `KEYCLOAK_MODE=existing`，填写既有 Realm 的 `KC_ISSUER`、有管理权限的短期令牌文件、现有公司认证流程与对应 ACR，以及要绑定的已启用公司账号。使用同一安装命令。需要单独访问管理 API 时，`KEYCLOAK_ADMIN_URL` 用于安装器，`GVA_IDENTITY_DIRECTORY_BASE_URL` 用于致慧的后台目录操作。既有 Realm 和账号遵循原有认证策略。

已有服务可在自己的 Keycloak 安装 [致慧登录主题](../keycloak/SHARED.md#致慧预览登录主题)，仅为致慧客户端选择 `gva-console`。夜莺客户端继续使用同一 issuer 和自己的回调地址。

## 运行边界

- 使用指定的 `GVA_IMAGE` 时，可传 `--prebuilt` 跳过源码镜像构建。镜像须包含内嵌致慧和随镜像交付的 `gva-identity` 初始化程序。
- 致慧 HTTPS 入口只允许配置的管理网段。签名退出通知使用独立的 POST 路由。Keycloak 公开域名只转发业务 Realm、资源和发现路径，管理接口通过独立访问路径使用。
- 用相同配置重跑安装命令会继续使用同一数据卷和凭据。更换 issuer 或实例域名时，应先迁移现有身份映射、回调和退出地址。
- 运行期的致慧安装配置通过只读挂载提供。通过安装入口维护该配置。
- 备份应包含致慧与 Keycloak 的 PostgreSQL 数据、致慧上传卷和私有安装状态目录。状态目录包含 JWT 签名密钥、令牌加密密钥及 OIDC 客户端凭据。
- 夜莺仍由各客户站点独立部署。工程师远程入口、VPN 和站点双向 TLS 按[托管中控部署说明](../../aiDoc/frontend-backend/site-control.md)接入。
