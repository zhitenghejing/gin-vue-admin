# 本地 Keycloak 统一身份接入

本次实现管理后台身份集中、OIDC 登录、平台短期 JWT、数据库会话和统一退出。微信小程序暂不实施。现有角色、菜单、按钮和 Casbin 继续由平台维护。

**当前 preview 使用共享 HTTPS Keycloak，见[共享身份运行手册](SHARED.md)。** 以下 18081 同源方案保留为早期本地开发记录，不能再用于启动已迁移的共享数据卷。


## 局域网运行

当前验证实例使用以下入口：

- 平台：`http://192.168.0.152:18081`
- Keycloak：`http://192.168.0.152:18081/keycloak/`

配置生成时显式指定局域网地址：

```bash
python3 deploy/keycloak/setup.py --host 192.168.0.152
python3 deploy/keycloak/configure.py --base-config /path/to/backend.yaml --database gva_identity_dev --host 192.168.0.152
docker compose -f deploy/keycloak/compose.yaml up -d
```

配置生成器写入被 Git 忽略的 `web/.env.identity.local`，由 `VITE_LISTEN_HOST` 控制监听地址；前端启动使用 `pnpm exec vite --mode identity`，不再加 `--host 127.0.0.1`。

`development-http-host` 只允许显式配置的私有 IP 使用 HTTP，不接受公网地址，也不默认允许其他内网地址。此设置用于局域网开发验证；HTTPS 的生产要求保持不变。浏览器需统一使用上述局域网地址。

现有 realm 切换地址时，需要先在 Keycloak 现有 Client 中更新 Redirect URIs、Web Origins 和退出回跳地址，再重建容器以应用新 hostname。导入文件不会覆盖现有 realm。保留原 Keycloak 数据卷和凭据。

同一 realm 的 issuer 主机地址变更后，迁移绑定并撤销旧平台会话：

```bash
cd server
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --previous-issuer http://127.0.0.1:18080/realms/gva-local
```

该命令允许同一 realm 的主机/代理路径变化，验证所有旧 subject 在新地址仍存在，保留业务用户 ID，不自动合并账户；应在新 Keycloak discovery 就绪、暂停登录期间执行。本次实例已完成迁移。既有会话需重新登录。当前 issuer 为 `http://192.168.0.152:18081/keycloak/realms/gva-local`。

## 启动

需要 Docker Compose、Go、Node/pnpm；配置生成器另外需要 Python 3 和 PyYAML。

在仓库根目录执行：

```bash
python3 deploy/keycloak/setup.py
docker compose -f deploy/keycloak/compose.yaml up -d
```

Keycloak 对浏览器通过 `http://127.0.0.1:18081/keycloak/` 访问（LAN 模式替换为配置的 IP），realm 为 `gva-local`。18080 仅监听服务器回环地址，供 Vite 同源反向代理使用。测试账号是 `dev-admin`，引导管理员为 `bootstrap-admin`。密码及客户端密钥随机生成，保存在 `deploy/keycloak/.local/credentials.json`，权限为 0600；该目录和 `.env` 均被 Git 忽略。

本 Compose 使用持久化 H2 的 `start-dev`，仅用于本地验证。生产应使用外部数据库、HTTPS、受控密钥注入与备份。镜像固定为 26.8.2；其 Admin API 新增了 `kc-admin-api` scope/受众要求，示例目录客户端已经配置。参考 [官方升级说明](https://www.keycloak.org/docs/26.8.2/upgrading/)。

realm 首次启动导入；之后重启不会覆盖已存在 realm。修改 `setup.py` 后，对已存在 realm 的变更需要使用管理台/API 显式应用，不能靠重启覆盖。保留 `.local/credentials.json`，避免密钥与现有 realm 不一致。

新 Realm 默认允许客户员工用临时密码开户，邮箱选填且首次登录无需邮箱验证。已有 Realm 参照[共享身份运行手册](SHARED.md#客户员工直接开户)核对并应用设置。

## 平台配置与迁移

先准备独立的本地测试数据库，再生成配置；生成器只写配置，不创建数据库：

```bash
python3 deploy/keycloak/configure.py --base-config /path/to/backend.yaml --database gva_identity_dev
cd server
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --migrate
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --init-login-role
```

需要访问 Keycloak 的 CLI 操作前，先在另一个终端启动前端反代：

```bash
cd web
pnpm exec vite --mode identity
```

把测试数据库中一个已有后台用户（例如 ID 1）显式绑定到 Keycloak `dev-admin` 的用户 ID；可在 Keycloak 用户详情中取得该 ID：

```bash
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --user-id 1 --subject KEYCLOAK_USER_ID
```

其他已有平台账号可逐个迁移，保留原平台用户 ID：

```bash
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --user-id USER_ID --provision
```

`--provision` 不迁移旧密码。管理员需要在 Keycloak 设置初始临时密码或配置邮件找回流程。遇到同名 Keycloak 账号时停止，由管理员核实身份后使用 `--subject` 显式绑定，不自动合并。已冻结账号仍可迁移，但不会因此被启用。

启动后端；前端若已按上一步启动，无需重复启动：

```bash
# server/
go run . -c ../deploy/keycloak/.local/backend.yaml

# web/
pnpm install
pnpm exec vite --mode identity
```

平台访问 `http://127.0.0.1:18081`，后端端口为 18888。请统一使用 `127.0.0.1`，不混用 `localhost`。Compose 的退出回调通过 `host.docker.internal:18888` 访问宿主后端；该地址与 Linux host-gateway 已配置。若更改端口或网络，须同步调整 Keycloak Client 的回调地址。

`allow-loopback-http: true` 仅允许显式回环地址使用 HTTP；默认关闭。回调、前端和退出返回地址必须同源。生产由同源反向代理转发 `/api`，路径须与 RouterPrefix 和代理重写一致。

生产配置建议通过以下环境变量注入密钥：

- `GVA_IDENTITY_CLIENT_SECRET`
- `GVA_IDENTITY_SERVICE_CLIENT_SECRET`
- `GVA_IDENTITY_ENCRYPTION_KEY`：Base64 编码的 32 字节随机密钥

平台 `jwt.signing-key` 至少 32 字节；加密密钥、签名密钥和客户端密钥分别生成。更换加密密钥会使已有平台会话无法续期，应安排重新登录。

## 管理行为

## Keycloak 建号与首次登录

推荐在 Keycloak 创建并启用账号。用户首次通过 OIDC 验证后，GVA 自动创建本地业务用户、`issuer + sub` 映射和默认角色关联；不再要求管理员预先建立普通用户映射。

```yaml
identity:
  auto-provision: true
  default-authority-id: 999001
```

首次初始化数据库后执行一次：

```bash
cd server
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --init-login-role
```

默认“统一登录用户”角色只关联欢迎页，允许 `GET /user/getUserInfo` 、`POST /menu/getMenu` 和 `POST /user/setUserAuthority`，可查看自己的账号资料，并切换到管理员已分配的角色；切换接口校验角色归属，不能切换未授予的角色。登录态、退出、刷新继续走认证端点。业务权限由已有管理员在 GVA 用户管理中另外分配。既有用户登录不会重置角色；新用户不会继承 888 或其他现有角色的权限。

建档在事务中完成，使用唯一身份记录和行锁处理并发；重复登录复用同一用户 ID。同名本地旧账号不会自动合并，新建本地登录名会追加稳定后缀。已删除用户保留的映射不会触发自动重建。

默认角色缺失或没有可访问首页时，建档回滚并明确提示角色配置问题。`auto-provision: false` 可保留显式绑定模式。

首个管理员仍应在首次登录前显式绑定到已有管理账号，以保留原有业务 ID 和管理权限；普通用户无需绑定。

以下兼容的管理操作仍可使用：

- 旧账号密码登录、平台密码修改/重置、旧 API Token 签发停止使用；旧令牌不再进入新的后台认证链。
- 后台新增用户会创建 Keycloak 账号，初始密码只交给 Keycloak，且首次登录要求修改；本地不保留可用密码。
- 后台编辑姓名/邮箱、启停账号同步到 Keycloak；冻结会撤销该身份全部平台会话并请求终止 Keycloak 会话。
- 删除后台用户会停用 Keycloak 身份并软删除本地后台用户，保留历史业务关联；不是硬删除身份。
- 头像、业务联系电话、界面偏好保留在平台；姓名、邮箱和密码在身份中心维护。
- 初次绑定使用 CLI；页面“绑定身份”还需要显式授予 `POST /user/bindIdentity` 的 Casbin 权限。
- 机器调用应使用独立机器身份设计，本次不把原来的长期 API Token 转成用户登录令牌。

Keycloak 的身份账号状态为权威来源。平台每次请求查询数据库会话与本地用户/角色；每个会话至多缓存 60 秒的 Keycloak 启用状态。续期强制检查身份，并刷新 Keycloak 会话。接收退出通知后立刻撤销匹配的平台会话；若通知丢失，后台短期令牌到期后的续期会重新验证 Keycloak 会话。直接在 Keycloak 修改用户状态时，不承诺零延迟。

平台 Access Token 有效期 5 分钟，仅放前端内存；平台刷新凭据使用 HttpOnly、SameSite=Lax Cookie，生产附加 Secure。刷新检查精确 Origin，逐次轮换凭据，5 秒内重复刷新返回 409、不返回新凭据，超过窗口的旧凭据重放撤销该会话。前端合并刷新并在可用时使用 Web Locks 跨标签页串行化。

账号创建/资料更新跨 Keycloak 和业务库，不具备跨系统原子事务。失败时返回错误；本地建档失败会尝试停用已创建身份。网络结果不确定时应核对 Keycloak 状态，再显式绑定或重试，不能按同名自动合并。

定期清理过期记录：

```bash
cd server
go run ./cmd/identity --config ../deploy/keycloak/.local/backend.yaml --cleanup
```

## 验证

```bash
make verify
make verify-all

# 仓库根目录：需要本地 Keycloak、已绑定测试账号和平台实例均运行。
python3 deploy/keycloak/smoke.py
```

冒烟覆盖真实授权码/PKCE、Cookie、刷新轮换、用户/菜单读取、旧登录入口禁用、错误 Origin 拒绝及退出后令牌失效。真实账号管理验证覆盖新增、停用、重新启用和归档删除；真实 Keycloak 主动退出验证覆盖后端通知。自动化测试还覆盖签名算法、受众/身份混用、账号冻结、绑定冲突、重放、有效期、加密和签名退出通知。

rebase 到最新 `origin/main` 后，历史代码生成测试的临时数据库与 vet 问题已由主分支修复；全包验证使用统一门禁，不再以旧基线跳过检查。

## 登录入口 502 回归

浏览器曾在独立的 18080 认证入口遇到 502。服务端和独立容器直连正常；在本机一条代理转发路径上可稳定复现“18081 正常、18080 返回 502”。这不证明用户电脑开启代理。修复通过统一浏览器入口规避额外端口依赖：`/keycloak` 由前端反代到 `127.0.0.1:18080`，Keycloak 固定公开 hostname 为平台 origin 加 `/keycloak`。Cookie、资源和 issuer 使用同一个前缀。

Vite 的 identity 模式启用 strictPort，避免端口被占用后静默切到其他端口而破坏回调。生产代理需要配置等价的 `/keycloak` 路由。

验证命令（测试代理不是平台依赖，可省略）：

```bash
python3 deploy/keycloak/check-entry.py --proxy http://127.0.0.1:7897
python3 deploy/keycloak/smoke.py --proxy http://127.0.0.1:7897
```

原错误页中的旧 18080 授权 URL 已失效，从平台登录页重新发起认证。

首次登录自动建档的真实验证：

```bash
python3 deploy/keycloak/jit-smoke.py --proxy http://127.0.0.1:7897
```

该脚本仅在 Keycloak 创建临时账号，经真实登录验证 GVA 自动建档、欢迎页权限、管理接口拒绝和重复登录复用，结束后停用临时账号。省略 `--proxy` 可直接运行。
