<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>客户与站点</h1>
      <div class="site-control-page-actions">
        <el-button :loading="loading" @click="load(); loadCustomerVPN()">刷新</el-button>
        <el-button v-if="tab === 'tenants'" type="primary" @click="edit('tenant')">新增客户</el-button>
        <el-button v-if="tab === 'sites'" type="primary" @click="edit('site')">新增站点</el-button>
        <el-button v-if="tab === 'sites' && onboardingGuide" tag="a" :href="onboardingGuide" download title="下载通用接入步骤，链接 7 天内有效">接入说明</el-button>
        <el-button v-if="tab === 'sites' && !autoConnect" :disabled="!certificateIssuance" :title="certificateIssuance ? '' : '中控尚未配置可用的签发密钥'" @click="certificateDialog = {}">签发证书</el-button>
        <el-button v-if="tab === 'sites' && customerPortal" tag="a" :href="customerPortal" target="_blank" rel="noopener">客户访问入口</el-button>
        <template v-if="tab === 'people'">
          <el-button @click="edit('person')">登记已有身份</el-button>
          <el-button type="primary" @click="credentialDialog = {}">新增客户员工</el-button>
        </template>
        <el-button v-if="(tab === 'people' || tab === 'grants') && localMiniAccount && !localMiniAccount.personId" @click="editLocalAccount">关联 GVA 用户 {{ localMiniAccount.username }}</el-button>
        <el-checkbox v-if="tab === 'grants'" v-model="showDeletedGrants">显示已删除</el-checkbox>
        <el-button v-if="tab === 'grants'" type="primary" @click="edit('grant')">新增授权</el-button>
      </div>
    </header>
    <el-tabs v-model="tab" class="site-control-panel">
      <el-tab-pane label="客户" name="tenants">
        <el-table :data="customers" v-loading="loading" row-key="id" empty-text="暂无客户">
          <el-table-column prop="name" label="客户名称" min-width="160" />
          <el-table-column prop="id" label="客户 UID" min-width="205" show-overflow-tooltip />
          <el-table-column label="VPN 配置" min-width="105">
            <template #default="{ row }">{{ row.vpn ? '已关联' : vpnLoaded ? '未关联' : '—' }}</template>
          </el-table-column>
          <el-table-column label="VPN 状态" min-width="105">
            <template #default="{ row }">
              <el-tag v-if="row.vpn" :type="row.vpn.status === 'online' ? 'success' : 'info'">{{ vpnStatusLabels[row.vpn.status] }}</el-tag>
              <span v-else>—</span>
            </template>
          </el-table-column>
          <el-table-column label="VPN 地址" min-width="130">
            <template #default="{ row }">{{ row.vpn?.address || '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="280">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('tenant', row)">编辑</el-button>
              <el-button type="primary" link @click="tab = 'sites'">客户站点</el-button>
              <el-button v-if="row.site && (wechatEnabled || officialEnabled)" type="primary" link @click="wechatSite = row.site">微信配置</el-button>
              <el-button type="danger" link :disabled="!vpnLoaded || Boolean(row.vpn && row.vpn.status !== 'offline')" :loading="deletingCustomer === row.id" @click="removeCustomer(row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="VPN 配置" name="vpn">
        <VPNHub v-if="tab === 'vpn'" :sites="records.sites" :tenants="records.tenants" @enroll="openVPN" @changed="load(); loadCustomerVPN()" />
      </el-tab-pane>
      <el-tab-pane label="客户站点" name="sites">
        <el-table v-loading="loading" :data="records.sites" row-key="id" empty-text="暂无客户站点">
          <el-table-column prop="name" label="站点名称" min-width="150" />
          <el-table-column label="所属客户" min-width="125">
            <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
          </el-table-column>
          <el-table-column label="接入方式" min-width="124">
            <template #default="{ row }">
              {{ row.autoConnect ? '自动接入' : '手动配置' }}
              <div v-if="row.tunnelAddress" class="site-control-note">{{ row.tunnelAddress }}</div>
            </template>
          </el-table-column>
          <el-table-column label="夜莺地址" min-width="216">
            <template #default="{ row }">
              <div v-if="row.localOrigin" class="site-control-origin" :title="row.localOrigin">{{ row.localOrigin }}</div>
              <el-tooltip :content="row.remoteOrigin" placement="top">
                <div class="site-control-origin" :class="{ 'site-control-note': row.autoConnect }">{{ row.remoteOrigin }}</div>
              </el-tooltip>
            </template>
          </el-table-column>
          <el-table-column label="接入状态" min-width="148">
            <template #default="{ row }">
              <el-tooltip :content="siteAccessState(row).hint" placement="top">
                <el-tag :type="siteAccessState(row).tone">{{ siteAccessState(row).label }}</el-tag>
              </el-tooltip>
            </template>
          </el-table-column>
          <el-table-column label="操作" min-width="260">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('site', row)">编辑</el-button>
              <el-button v-if="!row.autoConnect || !row.oidcReady" type="primary" link :loading="downloadingOIDC === row.id" @click="downloadSiteOIDC(row)">{{ row.autoConnect ? '重试网关注册' : row.oidcReady ? '下载 OIDC 配置' : '生成 OIDC 配置' }}</el-button>
              <el-button v-if="row.autoConnect && !row.vpnSiteId" type="primary" link @click="tab = 'vpn'">配置 VPN</el-button>
              <el-button v-else-if="row.autoConnect" type="primary" link :disabled="!autoConnect" :title="autoConnect ? '' : '中控尚未启用自动接入'" @click="vpnSite = siteEnrollment(row)">{{ row.accessExpiresAt ? '接入详情' : '获取接入码' }}</el-button>
              <el-button v-if="row.autoConnect && row.localOrigin" type="primary" link :disabled="!autoConnect" @click="oidcSite = row">SSO 配置</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="客户人员" name="people">
        <el-form inline>
          <el-form-item label="客户">
            <el-select v-model="peopleCustomer" filterable clearable placeholder="全部客户" class="min-w-48">
              <el-option v-for="tenant in records.tenants" :key="tenant.id" :value="tenant.id" :label="tenant.name" />
            </el-select>
          </el-form-item>
        </el-form>
        <el-table :data="employees" v-loading="loading" row-key="id" empty-text="暂无客户员工">
          <el-table-column prop="name" label="人员" min-width="140" />
          <el-table-column label="登录账号" min-width="150" show-overflow-tooltip>
            <template #default="{ row }">{{ row.username || '—' }}</template>
          </el-table-column>
          <el-table-column label="客户" min-width="125">
            <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
          </el-table-column>
          <el-table-column label="联系方式" min-width="190" show-overflow-tooltip>
            <template #default="{ row }">{{ [row.phone, row.email].filter(Boolean).join(' / ') || '—' }}</template>
          </el-table-column>
          <el-table-column label="身份状态" min-width="145">
            <template #default="{ row }">
              <el-tag :type="activationStatus(row).tone">{{ activationStatus(row).label }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="站点名册" min-width="135">
            <template #default="{ row }">{{ rosterLabel(row) }}</template>
          </el-table-column>
          <el-table-column label="操作" min-width="250">
            <template #default="{ row }">
              <el-button type="primary" link @click="isLocalPerson(row.id) ? editLocalAccount() : edit('person', row)">编辑</el-button>
              <el-button v-if="row.subject" :loading="checking === row.id" type="primary" link @click="checkPerson(row.id)">核对状态</el-button>
              <el-button v-if="canResetPassword(row)" type="primary" link @click="credentialDialog = { employee: row }">
                {{ row.passwordResetPending ? '继续重置' : '重置密码' }}
              </el-button>
            </template>
          </el-table-column>
        </el-table>
        <template v-if="incompleteOpenings.length">
          <h2 class="site-control-subsection-heading">未完成开户</h2>
          <el-table :data="incompleteOpenings" row-key="id">
            <el-table-column prop="username" label="登录账号" />
            <el-table-column label="客户" min-width="125">
              <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
            </el-table-column>
            <el-table-column label="开户状态" min-width="125">
              <template #default="{ row }">{{ row.state === 'failed' ? '开户失败' : '待完成' }}</template>
            </el-table-column>
            <el-table-column label="操作" width="120">
              <template #default="{ row }">
                <el-button type="primary" link @click="credentialDialog = { opening: row }">继续开户</el-button>
              </template>
            </el-table-column>
          </el-table>
        </template>
        <el-collapse class="site-control-history">
          <el-collapse-item title="历史邮件邀请" name="invitations">
            <el-table :data="records.invites" row-key="id" empty-text="暂无历史邮件邀请">
              <el-table-column prop="username" label="用户名" />
              <el-table-column prop="email" label="电子邮件" />
              <el-table-column label="客户" min-width="125">
                <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
              </el-table-column>
              <el-table-column label="邀请状态">
                <template #default="{ row }">{{ INVITATION_LABELS[row.state] ?? row.state }}</template>
              </el-table-column>
            </el-table>
          </el-collapse-item>
        </el-collapse>
      </el-tab-pane>
      <el-tab-pane label="工程师派工" name="assignments">
        <el-table :data="customerAssignments" v-loading="loading" row-key="id" empty-text="请先新增客户">
          <el-table-column prop="name" label="客户" min-width="160" />
          <el-table-column label="站点" min-width="160">
            <template #default="{ row }">{{ row.site?.name ?? '尚未登记站点' }}</template>
          </el-table-column>
          <el-table-column label="已派工程师" min-width="260">
            <template #default="{ row }">
              <span v-if="!row.engineers.length">—</span>
              <div v-else class="flex flex-wrap gap-2">
                <el-tag v-for="engineer in row.engineers" :key="engineer.id" :type="engineer.eligible ? 'info' : 'warning'">
                  {{ engineer.label }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="130">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('assignment', row)">{{ row.engineers.length ? '调整派工' : '分配工程师' }}</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="站点访问授权" name="grants">
        <el-table :data="visibleGrants" v-loading="loading" row-key="id" empty-text="暂无站点访问授权">
          <el-table-column label="人员" min-width="140">
            <template #default="{ row }">{{ nameOf('people', row.personId) }}</template>
          </el-table-column>
          <el-table-column label="站点" min-width="130">
            <template #default="{ row }">{{ nameOf('sites', row.siteId) }}</template>
          </el-table-column>
          <el-table-column label="渠道" width="100">
            <template #default="{ row }">{{ channels[row.channel] }}</template>
          </el-table-column>
          <el-table-column label="数据授权" min-width="135">
            <template #default="{ row }">{{ row.webScope === SITE_LOCAL_WEB_SCOPE ? '夜莺本地分配' : '中控业务组' }}</template>
          </el-table-column>
          <el-table-column label="有效至" min-width="175">
            <template #default="{ row }">{{ row.endsAt ? formatDate(row.endsAt) : '—' }}</template>
          </el-table-column>
          <el-table-column label="状态" min-width="130">
            <template #default="{ row }">
              <el-tag :type="grantStatus(row).tone">{{ grantStatus(row).label }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="190">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('grant', row)">编辑</el-button>
              <el-button v-if="row.active" type="danger" link @click="revoke(row)">删除</el-button>
              <el-button type="primary" link @click="openHistory(row)">历史</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
    </el-tabs>

    <SiteCertificateDialog
      v-if="certificateDialog" :tenants="records.tenants" :sites="records.sites" :tenant-id="certificateDialog.tenantId"
      @close="certificateDialog = null" @apply="applyCertificates"
    />
    <NativeOIDCDialog v-if="oidcSite" :key="oidcSite.id" :site="oidcSite" @close="oidcSite = null" />
    <SiteVPNDialog v-if="vpnSite" :key="vpnSite.id" :site="vpnSite" @close="vpnSite = null; load()" />
    <SiteWechatDrawer v-if="wechatSite" :key="wechatSite.id" :site="wechatSite" :wechat-enabled="wechatEnabled" :official-enabled="officialEnabled" @close="wechatSite = null" @saved="load" />
    <EmployeeCredentialDialog
      v-if="credentialDialog"
      :tenants="records.tenants"
      :openings="records.employeeOpenings"
      :opening="credentialDialog.opening"
      :employee="credentialDialog.employee"
      :size="appStore.drawerSize"
      @close="credentialDialog = null"
      @changed="refreshEmployee"
    />

    <el-drawer v-model="visible" :title="titles[kind]" :size="appStore.drawerSize" destroy-on-close>
      <el-form :model="form" class="site-control-form" label-position="top" @submit.prevent="submit">
        <template v-if="kind === 'tenant' || kind === 'site' || kind === 'person'">
          <el-form-item :label="kind === 'tenant' ? '客户名称' : kind === 'site' ? '站点名称' : '姓名'" required>
            <el-input v-model.trim="form.name" maxlength="120" />
          </el-form-item>
        </template>
        <el-form-item v-if="['site', 'person', 'localPerson'].includes(kind)" label="所属客户" required>
          <el-select v-model="form.tenantId" filterable :disabled="Boolean(form.id)" @change="clearSiteFingerprints">
            <el-option v-for="tenant in records.tenants" :key="tenant.id" :value="tenant.id" :label="tenant.name" :disabled="kind === 'site' && !form.id && sitesByCustomer.has(tenant.id)" />
          </el-select>
        </el-form-item>
        <template v-if="kind === 'site'">
          <el-form-item v-if="autoConnect && !form.id" label="接入方式">
            <el-radio-group v-model="form.autoConnect">
              <el-radio-button :value="true">自动接入</el-radio-button>
              <el-radio-button :value="false">手动配置</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <template v-if="form.autoConnect">
            <el-form-item label="院内夜莺地址" required>
              <el-input v-model.trim="form.localOrigin" placeholder="http://192.168.0.30:17000" maxlength="255" />
              <div class="site-control-note site-control-note--field">填院内访问夜莺的私网地址，可用 HTTP 或 HTTPS。院内服务无需开放公网端口。</div>
            </el-form-item>
            <el-form-item v-if="form.id" label="远程 HTTPS 入口">
              <el-input :model-value="form.remoteOrigin" readonly />
            </el-form-item>
            <el-alert v-else type="info" :closable="false" show-icon class="mb-4" title="保存后自动关联 VPN 并生成接入码，证书自动申请和续签。需要单点登录时，请另行生成「SSO 配置」并在夜莺保存。" />
          </template>
          <el-form-item v-else label="固定 HTTPS 远程地址" required><el-input v-model.trim="form.remoteOrigin" placeholder="https://site.example.com" /></el-form-item>
          <el-form-item label="院方线下约定" required><el-input v-model.trim="form.consent" type="textarea" :rows="3" maxlength="1024" placeholder="填写院方已确认的接入用途、授权人员和允许访问的范围" /></el-form-item>
          <el-form-item v-if="showSiteGroupControl" label="院方允许的业务组">
            <el-select v-model="form.approvedGroupIds" multiple filterable placeholder="留空表示允许本站点当前同步的全部业务组">
              <el-option v-for="id in form.groupIds ?? []" :key="id" :value="id" :label="'业务组 #' + id" />
            </el-select>
            <div class="site-control-note site-control-note--field">
              适用于旧版 Web、小程序和告警通知。按夜莺本地权限分配的 Web 授权不受此项影响。
            </div>
          </el-form-item>
          <el-form-item v-if="certificateIssuance && !form.autoConnect">
            <el-button :disabled="!form.tenantId || saving" @click="certificateDialog = { tenantId: form.tenantId }">签发证书</el-button>
            <div class="site-control-note site-control-note--field">{{ form.tenantId ? '可一次签发两张证书并填入指纹，保存站点后生效。' : '请先选择所属客户。' }}</div>
          </el-form-item>
          <el-form-item v-if="!form.autoConnect" label="夜莺同步证书 SHA-256 指纹" required><el-input v-model.trim="form.agentFingerprint" maxlength="64" /></el-form-item>
          <el-form-item v-if="!form.autoConnect" label="远程网关访问中控证书 SHA-256 指纹" required><el-input v-model.trim="form.gatewayFingerprint" maxlength="64" /></el-form-item>
        </template>
        <template v-if="kind === 'person'">
          <el-form-item label="认证发行方 Issuer" required><el-input v-model.trim="form.issuer" :disabled="Boolean(form.subject && originalSubject)" /></el-form-item>
          <el-form-item label="Keycloak 用户 ID" required><el-input v-model.trim="form.subject" :disabled="Boolean(originalSubject)" /></el-form-item>
          <el-form-item label="夜莺旧账号用户名（已核验时填写）"><el-input v-model.trim="form.localUsername" :disabled="Boolean(form.id) && personStatuses[form.id]?.roster !== 'mapping-error'" /></el-form-item>
          <el-form-item label="业务账号"><el-switch v-model="form.active" active-text="启用" /></el-form-item>
        </template>
        <template v-if="kind === 'localPerson'">
          <el-form-item label="GVA 用户名">{{ localMiniAccount?.username }}</el-form-item>
          <el-form-item label="夜莺账号用户名" required>
            <el-input v-model.trim="form.localUsername" maxlength="160" :disabled="Boolean(form.id) && localMiniAccount?.roster !== 'mapping-error'" />
          </el-form-item>
          <el-form-item v-if="form.id" label="业务人员"><el-switch v-model="form.active" active-text="启用" /></el-form-item>
        </template>
        <template v-if="kind === 'assignment'">
          <el-form-item label="客户">
            {{ nameOf('tenants', form.tenantId) }}
          </el-form-item>
          <el-form-item label="负责工程师">
            <el-select v-model="form.adminUserIds" multiple filterable placeholder="按姓名或致慧用户名搜索" no-data-text="暂无符合派工条件的致慧账号" class="w-full">
              <el-option v-for="engineer in assignmentOptions" :key="engineer.id" :value="engineer.id" :label="engineer.label" />
            </el-select>
            <div class="site-control-note site-control-note--field">
              可选账号须已启用、绑定统一身份并开通中控准入。派工后可在站点登记并同步后开通访问授权。
            </div>
          </el-form-item>
        </template>
        <template v-if="kind === 'grant'">
          <el-form-item v-if="!form.id" label="授予对象">
            <el-radio-group v-model="form.target" @change="form.personId = ''; form.siteId = ''">
              <el-radio-button value="person">指定人员</el-radio-button>
              <el-radio-button value="customer">客户全员</el-radio-button>
            </el-radio-group>
          </el-form-item>
          <el-form-item v-if="form.target === 'customer'" label="客户" required>
            <el-select v-model="form.tenantId" filterable @change="selectGrantCustomer">
              <el-option v-for="tenant in records.tenants" :key="tenant.id" :value="tenant.id" :label="tenant.name" :disabled="!sitesByCustomer.has(tenant.id)" />
            </el-select>
          </el-form-item>
          <el-form-item label="站点" required>
            <el-select v-model="form.siteId" filterable :disabled="Boolean(form.id) || form.target === 'customer'" @change="form.personId = ''">
              <el-option v-for="site in records.sites" :key="site.id" :value="site.id" :label="site.name" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="form.target !== 'customer'" label="人员" required>
            <el-select v-model="form.personId" filterable :disabled="Boolean(form.id)">
              <el-option v-if="form.id && !selectedGrantPerson" :value="form.personId" :label="nameOf('people', form.personId)" disabled />
              <el-option
                v-for="person in availablePeople" :key="person.id" :value="person.id"
                :label="isCurrentEngineer(person) ? person.name + '（本人）' : person.name"
                :disabled="isCurrentEngineer(person)"
              />
            </el-select>
            <div v-if="form.id && !selectedGrantPerson" class="site-control-note site-control-note--field">当前人员不符合本站点的授权条件。</div>
            <div v-else-if="selfGrant || !form.id && availablePeople.some(isCurrentEngineer)" class="site-control-note site-control-note--field">
              本人的站点访问权限请由其他管理员开通或续期。
            </div>
          </el-form-item>
          <el-form-item label="渠道" required>
            <el-select v-model="form.channel" :disabled="Boolean(form.id)" @change="form.personId = ''">
              <el-option v-for="(label, value) in channels" :key="value" :value="value" :label="label" />
            </el-select>
          </el-form-item>
          <el-form-item label="生效与到期" required>
            <el-date-picker v-model="form.period" type="datetimerange" start-placeholder="生效时间" end-placeholder="到期时间" />
          </el-form-item>
          <el-form-item v-if="form.id && form.channel === 'web' && !form.webScope && selectedSite?.localWebScopeReady" label="授权模式">
            <el-checkbox v-model="form.convertToLocal">改为由夜莺本地分配权限</el-checkbox>
            <div class="site-control-note site-control-note--field">
              切换后，原 Web 会话失效。工程师重新进入后使用夜莺本地分配的角色与业务组权限。
            </div>
          </el-form-item>
          <el-form-item v-if="form.id && !localWebGrant" label="业务组范围">
            <el-checkbox v-model="form.updateScope">更新为站点当前批准的全部业务组</el-checkbox>
          </el-form-item>
          <el-alert
            v-if="!selectedSite"
            title="请选择站点，系统将根据站点和网关状态确定授权方式。"
            type="info"
            :closable="false"
          />
          <el-alert
            v-else-if="localWebGrant"
            title="角色和业务组由夜莺本地管理员分配"
            :description="selectedSite?.localWebScopeReady ? '中控授权指定人员、站点和可访问时段。' : '等待站点和远程网关就绪后再保存。'"
            :type="selectedSite?.localWebScopeReady ? 'info' : 'warning'"
            :closable="false"
          />
          <el-alert
            v-else-if="form.channel === 'web'"
            :title="'旧版 Web 授权 · ' + grantGroups.length + ' 个业务组'"
            :description="'旧版 Web 授权按中控登记范围限制访问。获准业务组 ' + (grantGroups.join('、') || '尚未同步')"
            type="info"
            :closable="false"
          />
          <div v-else>获准业务组：{{ grantGroups.join('、') || '尚未同步' }}</div>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="saveDisabled" @click="submit">保存</el-button>
      </template>
    </el-drawer>
    <el-drawer v-model="historyVisible" title="授权历史" :size="appStore.drawerSize">
      <el-table :data="historyRows" v-loading="historyLoading" row-key="version" empty-text="暂无授权历史">
        <el-table-column prop="version" label="版本" width="66" />
        <el-table-column label="时间" min-width="145"><template #default="{ row }">{{ formatDate(row.at) }}</template></el-table-column>
        <el-table-column label="状态" width="80"><template #default="{ row }">{{ row.active ? '已开通' : '已撤销' }}</template></el-table-column>
        <el-table-column prop="actorId" label="操作人 ID" width="100" />
        <el-table-column label="范围" min-width="110"><template #default="{ row }">{{ row.webScope === SITE_LOCAL_WEB_SCOPE ? '夜莺本地分配' : row.groupIds?.join('、') }}</template></el-table-column>
        <el-table-column prop="consent" label="院方约定" min-width="150" show-overflow-tooltip />
        <el-table-column label="有效至" min-width="145"><template #default="{ row }">{{ formatDate(row.endsAt) }}</template></el-table-column>
      </el-table>
      <el-pagination v-model:current-page="historyPage" class="site-control-pagination" :page-size="30" :pager-count="5" :total="historyTotal" layout="prev, pager, next" @current-change="loadHistory" />
    </el-drawer>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { useAppStore, useUserStore } from '@/pinia'
import EmployeeCredentialDialog from './employee-credential-dialog.vue'
import SiteCertificateDialog from './site-certificate-dialog.vue'
import NativeOIDCDialog from './native-oidc-dialog.vue'
import SiteVPNDialog from './site-vpn-dialog.vue'
import SiteWechatDrawer from './site-wechat-drawer.vue'
import VPNHub from './vpn-hub.vue'
import { siteAccessState, siteEnrollment, siteInput, siteProblem } from './site-onboarding.js'
import './site-control.scss'
import {
  deleteTenant, getCustomerVPN, getGrantHistory, getLocalMiniAccount, getPersonStatus, getSiteControl, getSiteOIDC,
  provisionSiteOIDC, saveAssignment, saveCustomerGrants, saveGrant, saveLocalMiniAccount, savePerson, saveSite, saveTenant, revokeGrant
} from '../api/site-control.js'

defineOptions({ name: 'SiteControlManage' })

const channels = { web: 'Web', mobile: '小程序', notify: '告警通知' }
const SITE_LOCAL_WEB_SCOPE = 'site-local'
const rosterLabels = { synced: '已同步', syncing: '待同步', 'no-site': '尚未登记站点', 'mapping-error': '账号关联失败' }
const INVITATION_LABELS = { pending: '待发送', invited: '已发送', 'delivery-failed': '发送失败' }
const EMPLOYEE_ACTIVATION = {
  active: { label: '已激活', tone: 'success', canReset: true },
  pending: { label: '待修改临时密码', tone: 'warning', canReset: true },
  'reset-pending': { label: '密码重置未完成', tone: 'warning', canReset: true },
  disabled: { label: '身份已禁用', tone: 'info' }
}
const personStatuses = ref({})
const checking = ref('')
const historyVisible = ref(false)
const historyLoading = ref(false)
const historyID = ref('')
const historyRows = ref([])
const historyPage = ref(1)
const historyTotal = ref(0)
const titles = {
  tenant: '客户', site: '站点', person: '客户员工身份', localPerson: '关联 GVA 用户与夜莺账号',
  assignment: '工程师派工', grant: '站点访问授权'
}
const appStore = useAppStore()
const userStore = useUserStore()
const records = ref({ tenants: [], sites: [], people: [], invites: [], employeeOpenings: [], engineers: [], assignments: [], grants: [] })
const tab = ref('tenants')
const peopleCustomer = ref('')
const showDeletedGrants = ref(false)
const visibleGrants = computed(() => records.value.grants.filter((grant) => grant.active || showDeletedGrants.value))
const autoConnect = ref(false)
const certificateIssuance = ref(false)
const certificateDialog = ref(null)
const downloadingOIDC = ref('')
const localMiniAccount = ref(null)
const vpnByCustomer = ref([])
const vpnLoaded = ref(false)
const wechatEnabled = ref(false)
const officialEnabled = ref(false)
const onboardingGuide = ref('')
const customerPortal = ref('')
const deletingCustomer = ref('')
const vpnStatusLabels = { online: '在线', offline: '离线', unknown: '状态未知' }
let refreshTimer
let checkingGrants = false
let readingCustomerVPN = false
const sitesByCustomer = computed(() => new Map(records.value.sites.map((site) => [site.tenantId, site])))
const customers = computed(() => {
  const bindings = new Map()
  for (const vpn of vpnByCustomer.value) {
    const current = bindings.get(vpn.tenantId)
    if (!current || current.status === 'offline') bindings.set(vpn.tenantId, vpn)
  }
  return records.value.tenants.map((customer) => ({ ...customer, vpn: bindings.get(customer.id), site: sitesByCustomer.value.get(customer.id) }))
})
const vpnSite = ref(null)
const oidcSite = ref(null)
const wechatSite = ref(null)
const credentialDialog = ref(null)
const visible = ref(false)
const loading = ref(false)
const saving = ref(false)
const kind = ref('')
const form = ref({})
const originalSubject = ref('')
let overviewRequest = 0
const matchesPeopleCustomer = (row) => !peopleCustomer.value || peopleCustomer.value === row.tenantId
const incompleteOpenings = computed(() => records.value.employeeOpenings.filter((opening) => opening.state !== 'ready' && matchesPeopleCustomer(opening)))
const employees = computed(() => {
  const openings = new Map(records.value.employeeOpenings.map((opening) => [opening.id, opening]))
  const invitations = new Map(records.value.invites.filter((invitation) => invitation.state === 'invited').map((invitation) => [invitation.id, invitation]))
  return records.value.people.flatMap((person) => {
    if (person.kind !== 'employee' || !matchesPeopleCustomer(person)) return []
    const opening = openings.get(person.id)
    if (opening && opening.state !== 'ready') return []
    const profile = opening ?? invitations.get(person.id)
    const username = isLocalPerson(person.id) ? localMiniAccount.value.username : profile?.username
    return [{ ...person, username, phone: profile?.phone, email: profile?.email }]
  })
})
const engineerOptions = computed(() => records.value.engineers.map((engineer) => ({
  id: engineer.adminUserId,
  label: engineer.name && engineer.name !== engineer.username ? `${engineer.name}（${engineer.username}）` : engineer.username,
  eligible: true
})))
const eligibleEngineers = computed(() => new Map(engineerOptions.value.map((engineer) => [engineer.id, engineer])))
const customerAssignments = computed(() => {
  const people = new Map(records.value.people.map((person) => [person.id, person.name]))
  const assignments = new Map()
  for (const assignment of records.value.assignments) {
    if (!assignment.active) continue
    const id = assignment.adminUserId
    const engineer = eligibleEngineers.value.get(id)
    const name = people.get(assignment.personId) || `致慧用户 #${id}`
    const engineers = assignments.get(assignment.tenantId) ?? []
    engineers.push(engineer ?? { id, label: `${name}（当前不可派工）`, eligible: false })
    assignments.set(assignment.tenantId, engineers)
  }
  return records.value.tenants.map((tenant) => ({
    ...tenant,
    site: sitesByCustomer.value.get(tenant.id),
    engineers: assignments.get(tenant.id) ?? []
  }))
})
const assignmentOptions = computed(() => {
  const customer = customerAssignments.value.find((row) => row.id === form.value.tenantId)
  const retained = customer?.engineers.filter((engineer) => !engineer.eligible) ?? []
  return [...engineerOptions.value, ...retained]
})
const assignmentChanged = computed(() => {
  if (kind.value !== 'assignment') return false
  const { adminUserIds, expectedAdminUserIds } = form.value
  return adminUserIds.length !== expectedAdminUserIds.length || adminUserIds.some((id) => !expectedAdminUserIds.includes(id))
})
const selectedSite = computed(() => records.value.sites.find((site) => site.id === form.value.siteId))
const showSiteGroupControl = computed(() => Boolean(form.value.id && (
  !form.value.localWebScopeReady || form.value.mobileEnabled || form.value.notifyEnabled ||
  records.value.grants.some((grant) => grant.siteId === form.value.id && grant.webScope !== SITE_LOCAL_WEB_SCOPE)
)))
const localWebGrant = computed(() => form.value.channel === 'web' && (
  form.value.webScope === SITE_LOCAL_WEB_SCOPE ||
  form.value.convertToLocal ||
  !form.value.id && selectedSite.value?.localWebScopeReady
))
const grantGroups = computed(() => {
  const site = selectedSite.value
  if (!site?.groupIds) return []
  const approved = site.approvedGroupIds?.length ? site.groupIds.filter((id) => site.approvedGroupIds.includes(id)) : site.groupIds
  return form.value.id && !form.value.updateScope ? approved.filter((id) => form.value.groupIds.includes(id)) : approved
})
const availablePeople = computed(() => records.value.people.filter((person) => {
  const site = selectedSite.value
  if (!person.active || !site || isLocalPerson(person.id) && form.value.channel !== 'mobile') return false
  if (person.kind === 'employee') return person.tenantId === site.tenantId && !person.passwordResetPending
  return records.value.assignments.some((assignment) => assignment.active && assignment.tenantId === site.tenantId &&
    assignment.personId === person.id && eligibleEngineers.value.has(assignment.adminUserId))
}))
const isCurrentEngineer = (person) => person.kind === 'engineer' && person.adminUserId === userStore.userInfo.ID
const selectedGrantPerson = computed(() => availablePeople.value.find((person) => person.id === form.value.personId))
const selfGrant = computed(() => selectedGrantPerson.value && isCurrentEngineer(selectedGrantPerson.value))
const saveDisabled = computed(() => (kind.value === 'assignment' && !assignmentChanged.value) ||
  (kind.value === 'grant' && (selfGrant.value || (Boolean(form.value.id) && !selectedGrantPerson.value) ||
    (localWebGrant.value && !selectedSite.value?.localWebScopeReady))))

function nameOf(type, id) {
  return records.value[type].find((item) => item.id === id)?.name ?? (id || '—')
}

function isLocalPerson(id) {
  return Boolean(id && id === localMiniAccount.value?.personId)
}

function activationStatus(row) {
  if (!row.subject) return { label: '待绑定', tone: 'info' }
  if (!row.active) return { label: '业务账号已停用', tone: 'info' }
  if (isLocalPerson(row.id)) return { label: 'GVA 本地用户', tone: 'success' }
  if (row.passwordResetPending) return EMPLOYEE_ACTIVATION['reset-pending']
  return EMPLOYEE_ACTIVATION[personStatuses.value[row.id]?.activation] ?? { label: '已绑定，待核对', tone: 'info' }
}

function rosterLabel(row) {
  const checked = rosterLabels[isLocalPerson(row.id) ? localMiniAccount.value.roster : personStatuses.value[row.id]?.roster]
  if (checked) return checked
  return records.value.sites.some((site) => site.tenantId === row.tenantId) ? '待核对' : rosterLabels['no-site']
}

function canResetPassword(row) {
  return Boolean(activationStatus(row).canReset)
}

async function checkPerson(id) {
  if (checking.value) return
  checking.value = id
  try {
    if (isLocalPerson(id)) {
      await loadLocalMiniAccount(overviewRequest)
      return
    }
    const res = await getPersonStatus(id)
    if (res.code === 0) personStatuses.value[id] = res.data
  } finally {
    checking.value = ''
  }
}

async function refreshEmployee(id) {
  await load()
  if (id) await checkPerson(id)
}

function openHistory(row) {
  historyID.value = row.id
  historyPage.value = 1
  historyRows.value = []
  historyTotal.value = 0
  historyVisible.value = true
  loadHistory()
}

async function loadHistory() {
  const id = historyID.value
  const page = historyPage.value
  historyLoading.value = true
  try {
    const res = await getGrantHistory({ id, page })
    if (res.code === 0 && id === historyID.value && page === historyPage.value) {
      historyRows.value = res.data.list ?? []
      historyTotal.value = res.data.total
    }
  } finally {
    if (id === historyID.value && page === historyPage.value) historyLoading.value = false
  }
}

function grantStatus(row) {
  if (!row.active) return { tone: 'info', label: '已撤销' }
  if (new Date(row.endsAt) <= new Date()) return { tone: 'info', label: '已过期' }
  if (new Date(row.startsAt) > new Date()) return { tone: 'warning', label: '未生效' }
  if (row.mappingFailed) return { tone: 'danger', label: '夜莺账号关联失败' }
  if (row.synced === false) return { tone: 'warning', label: '待同步' }
  return { tone: 'success', label: '有效' }
}

async function refreshPendingGrants() {
  if (checkingGrants || loading.value || saving.value || visible.value || document.hidden) return
  if (!records.value.grants.some((grant) => grant.active && grant.synced === false && new Date(grant.endsAt) > new Date())) return
  const request = overviewRequest
  checkingGrants = true
  try {
    const res = await getSiteControl(true)
    if (res.code !== 0 || request !== overviewRequest || tab.value !== 'grants' || visible.value) return
    records.value.grants = res.data.grants
    records.value.sites = res.data.sites
    records.value.people = res.data.people
  } catch {
    return
  } finally {
    checkingGrants = false
  }
}

async function load() {
  const request = ++overviewRequest
  loading.value = true
  try {
    const res = await getSiteControl()
    if (res.code !== 0 || request !== overviewRequest) return
    records.value = Object.fromEntries(Object.keys(records.value).map((key) => [key, res.data[key] ?? []]))
    personStatuses.value = {}
    wechatEnabled.value = Boolean(res.data.wechatEnabled)
    officialEnabled.value = Boolean(res.data.officialEnabled)
    autoConnect.value = Boolean(res.data.autoConnect)
    certificateIssuance.value = Boolean(res.data.certificateIssuance)
    onboardingGuide.value = res.data.onboardingGuide ?? ''
    customerPortal.value = res.data.customerPortal ?? ''
    if (wechatEnabled.value) await loadLocalMiniAccount(request)
    else localMiniAccount.value = null
  } finally {
    if (request === overviewRequest) loading.value = false
  }
}

async function loadLocalMiniAccount(request) {
  try {
    const res = await getLocalMiniAccount()
    if (request === overviewRequest && res.code === 0) localMiniAccount.value = res.data ?? null
  } catch {
    if (request === overviewRequest) localMiniAccount.value = null
  }
}

async function loadCustomerVPN() {
  if (readingCustomerVPN) return
  readingCustomerVPN = true
  try {
    const res = await getCustomerVPN()
    vpnLoaded.value = res.code === 0
    if (vpnLoaded.value) vpnByCustomer.value = res.data ?? []
  } catch {
    vpnLoaded.value = false
  } finally {
    readingCustomerVPN = false
  }
}

async function removeCustomer(customer) {
  if (deletingCustomer.value) return
  try {
    await ElMessageBox.confirm(
      `删除「${customer.name}」及其站点、客户人员、派工和访问授权？离线 VPN 配置也会移除。`,
      '删除客户',
      { type: 'warning', confirmButtonText: '删除' }
    )
  } catch {
    return
  }
  deletingCustomer.value = customer.id
  try {
    const res = await deleteTenant(customer.id)
    if (res.code === 0) {
      ElMessage.success('客户已删除')
      await load()
    }
  } finally {
    deletingCustomer.value = ''
    await loadCustomerVPN()
  }
}

function editLocalAccount() {
  const account = localMiniAccount.value
  if (!account) return
  edit('localPerson', { id: account.personId, personId: account.personId, tenantId: account.tenantId,
    localUsername: account.localUsername, active: account.personId ? account.active : true })
}

function edit(type, row = {}) {
  kind.value = type
  originalSubject.value = row.subject ?? ''
  form.value = { active: true, kind: 'employee', channel: 'web', target: 'person', ...row }
  if (type === 'assignment') {
    const expectedAdminUserIds = row.engineers.map((engineer) => engineer.id)
    form.value = { tenantId: row.id, adminUserIds: [...expectedAdminUserIds], expectedAdminUserIds }
  }
  if (type === 'site') {
    form.value.approvedGroupIds = [...(row.approvedGroupIds ?? [])]
    form.value.autoConnect = row.id ? Boolean(row.autoConnect) : autoConnect.value
  }
  if (type === 'grant' && row.startsAt && row.endsAt) form.value.period = [new Date(row.startsAt), new Date(row.endsAt)]
  visible.value = true
}

function clearSiteFingerprints() {
  if (kind.value !== 'site') return
  form.value.agentFingerprint = ''
  form.value.gatewayFingerprint = ''
}

function applyCertificates(pair) {
  certificateDialog.value = null
  if (!visible.value) edit('site', sitesByCustomer.value.get(pair.tenantId) ?? { tenantId: pair.tenantId })
  if (kind.value !== 'site' || form.value.tenantId !== pair.tenantId) return
  if (form.value.id && form.value.autoConnect) return
  Object.assign(form.value, pair, { autoConnect: false })
  ElMessage.success('已填入指纹，保存站点后生效')
}

function selectGrantCustomer(tenantId) {
  form.value.siteId = sitesByCustomer.value.get(tenantId)?.id ?? ''
}

function openVPN(site) {
  const business = records.value.sites.find((item) => item.autoConnect && item.tenantId === site.tenantId)
  if (!business) {
    vpnSite.value = site
    return
  }
  if (!autoConnect.value) {
    ElMessage.warning('请在客户站点检查自动接入配置')
    tab.value = 'sites'
    return
  }
  vpnSite.value = siteEnrollment({ ...business, vpnSiteId: site.id, tunnelAddress: site.tunnelAddress }, site.autoIssue)
}

async function downloadSiteOIDC(site) {
  if (downloadingOIDC.value) return
  downloadingOIDC.value = site.id
  try {
    if (!site.oidcReady) {
      const result = await provisionSiteOIDC(site.id)
      if (result.code !== 0) return
      await load()
    }
    if (site.autoConnect) {
      ElMessage.success('远程网关已注册')
      return
    }
    const result = await getSiteOIDC(site.id)
    if (!(result.data instanceof Blob) || !result.data.type.startsWith('application/zip')) return
    const url = URL.createObjectURL(result.data)
    const link = document.createElement('a')
    link.href = url
    link.download = `nightingale-oidc-${site.id}.zip`
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } finally {
    downloadingOIDC.value = ''
  }
}

const fields = {
  tenant: ['id', 'name'],
  person: ['id', 'name', 'kind', 'tenantId', 'issuer', 'subject', 'localUsername', 'active'],
  localPerson: ['personId', 'tenantId', 'localUsername', 'active'],
  assignment: ['tenantId', 'adminUserIds', 'expectedAdminUserIds'],
  grant: ['personId', 'siteId', 'channel', 'startsAt', 'endsAt', 'grantId', 'expectedVersion', 'updateScope', 'webScope']
}

async function submit() {
  if (saving.value || saveDisabled.value) return
  const action = kind.value
  const values = { ...form.value }
  if (action === 'site') {
    const problem = siteProblem(values)
    if (problem) {
      ElMessage.warning(problem)
      return
    }
  }
  const actions = { tenant: saveTenant, site: saveSite, person: savePerson, localPerson: saveLocalMiniAccount,
    assignment: saveAssignment, grant: saveGrant }
  if (action === 'grant') {
    if (!values.period?.length || !values.siteId || values.period[0] >= values.period[1] ||
      !(values.target === 'customer' ? values.tenantId : values.personId)) {
      ElMessage.warning('请选择站点、人员和有效的授权时间')
      return
    }
    const [start, end] = values.period
    Object.assign(values, { startsAt: start.toISOString(), endsAt: end.toISOString() })
    if (values.id) Object.assign(values, { grantId: values.id, expectedVersion: values.version })
    else if (values.target === 'person') {
      const prior = records.value.grants.find((grant) => grant.siteId === values.siteId && grant.personId === values.personId && grant.channel === values.channel)
      if (prior?.active && new Date(prior.endsAt) > new Date()) {
        ElMessage.warning('该人员已有此渠道的授权，请在授权列表编辑')
        return
      }
      if (prior) Object.assign(values, { grantId: prior.id, expectedVersion: prior.version, updateScope: true })
    }
    if (localWebGrant.value) Object.assign(values, { webScope: SITE_LOCAL_WEB_SCOPE, updateScope: false })
    delete values.period
  }
  if (['person', 'localPerson'].includes(action) && !values.tenantId) {
    ElMessage.warning('请选择客户员工的所属客户')
    return
  }
  if (action === 'localPerson' && !values.localUsername) {
    ElMessage.warning('请填写夜莺账号用户名')
    return
  }
  saving.value = true
  try {
    if (action === 'grant' && values.target === 'customer') {
      const { tenantId, siteId, channel, startsAt, endsAt } = values
      const res = await saveCustomerGrants({ tenantId, siteId, channel, startsAt, endsAt })
      if (res.code === 0) {
        ElMessage.success(`已授权 ${res.data.saved} 人，跳过 ${res.data.skipped} 人`)
        visible.value = false
        await load()
      }
      return
    }
    if (action === 'site' && values.id && !values.autoConnect) {
      const prior = records.value.sites.find((site) => site.id === values.id)
      if (prior && (prior.agentFingerprint !== values.agentFingerprint || prior.gatewayFingerprint !== values.gatewayFingerprint)) {
        try {
          await ElMessageBox.confirm('保存后旧证书将无法接入，本站现有访问授权将被撤销。请确认已准备切换证书，并在切换后重新授权。', '更换站点证书', {
            type: 'warning', confirmButtonText: '更换并撤销授权', cancelButtonText: '暂不更换'
          })
        } catch { return }
      }
    }
    if (action === 'assignment' && values.expectedAdminUserIds.some((id) => !values.adminUserIds.includes(id))) {
      try {
        await ElMessageBox.confirm('将结束被移除工程师的派工，并撤销他们在该客户站点已有的访问授权。', '确认调整派工', { type: 'warning' })
      } catch {
        return
      }
    }
    const payload = action === 'site' ? siteInput(values) : Object.fromEntries(fields[action].filter((key) => values[key] !== undefined).map((key) => [key, values[key]]))
    const res = await actions[action](payload)
    if (res.code === 0) {
      visible.value = false
      if (action === 'site' && !values.id && !res.data.oidcReady) ElMessage.warning(res.msg)
      else ElMessage.success('已保存')
      await load()
      if (action === 'site' && !values.id && res.data.autoConnect) {
        await loadCustomerVPN()
        vpnSite.value = siteEnrollment(res.data, true)
      }
    }
  } finally {
    saving.value = false
  }
}

async function revoke(row) {
  try {
    await ElMessageBox.confirm(`删除“${nameOf('people', row.personId)}”在“${nameOf('sites', row.siteId)}”的${channels[row.channel]}授权并结束其访问？`, '删除授权', { type: 'warning' })
  } catch {
    return
  }
  const res = await revokeGrant(row.id)
  if (res.code === 0) {
    ElMessage.success('已撤销')
    await load()
  }
}

onMounted(() => {
  load()
  loadCustomerVPN()
  refreshTimer = window.setInterval(() => {
    if (tab.value === 'tenants') loadCustomerVPN()
    if (tab.value === 'grants') refreshPendingGrants()
  }, 5000)
})
watch(tab, (value) => {
  if (value === 'tenants') loadCustomerVPN()
  if (value === 'sites') load()
})
onUnmounted(() => window.clearInterval(refreshTimer))
</script>
