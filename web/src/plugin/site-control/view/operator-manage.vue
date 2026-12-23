<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>客户与站点</h1>
      <div class="site-control-page-actions">
        <el-button :loading="loading" @click="refreshPage">刷新</el-button>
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
        <el-checkbox v-if="tab === 'grants'" v-model="showDeletedGrants">显示已撤销</el-checkbox>
        <el-button v-if="tab === 'grants'" type="primary" @click="edit('grant')">新增授权</el-button>
      </div>
    </header>
    <el-alert v-if="cleanupNotice" :title="cleanupNotice" type="warning" :closable="false" show-icon class="mb-3" />
    <el-tabs v-model="tab" class="site-control-panel">
      <el-tab-pane label="客户" name="tenants">
        <el-table :data="customers" v-loading="loading" row-key="id" empty-text="暂无客户">
          <el-table-column prop="name" label="客户名称" min-width="160" />
          <el-table-column prop="id" label="客户 UID" min-width="205" show-overflow-tooltip />
          <el-table-column label="VPN 配置" min-width="105">
            <template #default="{ row }">{{ vpnLoaded ? (row.vpn ? '已关联' : '未关联') : '状态未知' }}</template>
          </el-table-column>
          <el-table-column label="VPN 状态" min-width="105">
            <template #default="{ row }">
              <el-tag v-if="vpnLoaded && row.vpn" :type="row.vpn.status === 'online' ? 'success' : 'info'">{{ vpnStatusLabels[row.vpn.status] }}</el-tag>
              <span v-else>—</span>
            </template>
          </el-table-column>
          <el-table-column label="VPN 地址" min-width="130">
            <template #default="{ row }">{{ vpnLoaded && row.vpn?.address || '—' }}</template>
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
        <VPNHub ref="vpnHub" v-if="tab === 'vpn'" :sites="records.sites" :tenants="records.tenants" @enroll="openVPN" @changed="load(); loadCustomerVPN()" />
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
              <el-tag v-if="overviewStale" type="info">状态未知</el-tag>
              <el-tooltip v-else :content="siteAccessState(row).hint" placement="top">
                <el-tag :type="siteAccessState(row).tone">{{ siteAccessState(row).label }}</el-tag>
              </el-tooltip>
              <div v-if="!overviewStale && row.scopeReviewRequired" class="site-control-note">业务组待复核</div>
            </template>
          </el-table-column>
          <el-table-column label="同步版本 / Web 网关" min-width="170">
            <template #default="{ row }">
              <span v-if="overviewStale">状态未知，请刷新</span>
              <template v-else>
                <div>{{ row.healthy ? '在线' : '离线' }} {{ row.readyVersion }} / {{ row.version }} · {{ row.gatewayHealthy ? '网关正常' : '网关未就绪' }}</div>
                <div class="site-control-note">最近回执 {{ Date.parse(row.observedAt) > 0 ? formatDate(row.observedAt) : '暂无' }}</div>
                <div v-if="row.autoConnect" class="site-control-note">{{ row.remoteSsoExported ? 'SSO 已导出，登录需实测' : '双客户端 SSO 待导出' }}</div>
              </template>
            </template>
          </el-table-column>
          <el-table-column label="操作" min-width="320">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('site', row)">编辑</el-button>
              <el-button v-if="!row.autoConnect || !row.oidcReady" type="primary" link :loading="downloadingOIDC === row.id" @click="downloadSiteOIDC(row)">{{ row.autoConnect ? '重试网关注册' : row.oidcReady ? '下载 OIDC 配置' : '生成 OIDC 配置' }}</el-button>
              <el-button v-if="row.autoConnect && !row.vpnSiteId" type="primary" link @click="tab = 'vpn'">配置 VPN</el-button>
              <el-button v-else-if="row.autoConnect" type="primary" link :disabled="!autoConnect" :title="autoConnect ? '' : '中控尚未启用自动接入'" @click="vpnSite = siteEnrollment(row)">{{ row.accessExpiresAt ? '接入详情' : '获取接入码' }}</el-button>
              <el-button v-if="row.autoConnect && row.localOrigin" type="primary" link :disabled="!autoConnect" @click="oidcSite = row">SSO 配置</el-button>
              <el-button type="danger" link :loading="removing === row.id" @click="removeRecord('site', row)">删除</el-button>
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
          <el-table-column v-if="wechatEnabled" label="微信绑定" width="180">
            <template #default="{ row }">
              <span v-if="loading || querying">查询中</span>
              <el-button v-else-if="bindingFailed" type="primary" link @click="refreshBindings">查询失败，重试</el-button>
              <template v-else>
                <el-tag disable-transitions :type="mobileLinks.has(row.id) ? 'success' : 'info'">{{ mobileLinks.has(row.id) ? '已绑定' : '未绑定' }}</el-tag>
                <el-button
                  v-if="!loading && mobileLinks.has(row.id)" class="ml-2" type="danger" link
                  :loading="unlinking === row.id" :disabled="Boolean(unlinking)"
                  @click="unlink(row, nameOf('tenants', row.tenantId))"
                >解除绑定</el-button>
              </template>
            </template>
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
          <el-table-column label="操作" min-width="365">
            <template #default="{ row }">
              <el-button type="primary" link :disabled="row.passwordResetPending" @click="isLocalPerson(row.id) ? editLocalAccount() : edit('person', row)">编辑</el-button>
              <el-button v-if="row.subject && !isLocalPerson(row.id)" :loading="personStatuses[row.id]?.loading" type="primary" link @click="refreshStatus(row.id)">
                {{ personStatuses[row.id]?.failed ? '重试' : '刷新状态' }}
              </el-button>
              <el-button v-if="canResetPassword(row)" :disabled="Boolean(resetProblem(row))" type="primary" link @click="credentialDialog = { employee: row }">
                {{ resetProblem(row) || (row.passwordResetPending ? '继续重置' : '重置密码') }}
              </el-button>
              <el-button type="danger" link :disabled="row.passwordResetPending" :loading="removing === row.id" @click="removeRecord('employee', row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>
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
            <template #default="{ row }">{{ row.accessState === 'employee-scope' ? '员工范围待确认' : row.webScope === SITE_LOCAL_WEB_SCOPE ? '夜莺本地分配' : '中控业务组' }}</template>
          </el-table-column>
          <el-table-column label="有效至" min-width="175">
            <template #default="{ row }">{{ row.endsAt ? formatDate(row.endsAt) : '—' }}</template>
          </el-table-column>
          <el-table-column label="授权时段" min-width="105">
            <template #default="{ row }">
              <el-tag :type="grantPeriod(row, now).tone">{{ grantPeriod(row, now).label }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="渠道同步" min-width="150">
            <template #default="{ row }">{{ row.active && Date.parse(row.endsAt) > now ? grantAccess(row, sitesById.get(row.siteId), overviewStale) : '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="220">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('grant', row)">{{ !row.active ? '重新授权' : row.accessState === 'employee-scope' ? '确认范围' : Date.parse(row.endsAt) <= now ? '续期' : '编辑' }}</el-button>
              <el-button v-if="row.active" type="danger" link @click="revoke(row)">撤销</el-button>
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
    <SiteWechatDrawer v-if="wechatSite" :key="wechatSite.id" :site="wechatSite" :grants="records.grants" :wechat-enabled="wechatEnabled" :official-enabled="officialEnabled" @close="wechatSite = null" @saved="load" />
    <EmployeeCredentialDialog
      v-if="credentialDialog"
      :tenants="records.tenants"
      :employee="credentialDialog.employee"
      :size="appStore.drawerSize"
      @close="credentialDialog = null"
      @changed="load()"
    />

    <el-drawer v-model="visible" :title="kind === 'grant' && form.restore ? '重新授权' : titles[kind]" :before-close="closeEditor" :size="appStore.drawerSize" destroy-on-close>
      <el-form :disabled="saving" :model="form" class="site-control-form" label-position="top" @submit.prevent="submit">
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
          <el-alert v-if="form.scopeReviewRequired" type="warning" :closable="false" title="重新配对后原批准范围仅供参考。请等待同步完成，核实业务组后再确认。员工 Web 授权不可留空。" />
          <el-form-item v-if="form.id" label="院方允许的业务组">
            <el-select v-model="form.approvedGroupIds" @change="form.confirmScope = false" multiple filterable placeholder="员工 Web 需明确选择业务组">
              <el-option v-for="id in form.groupIds ?? []" :key="id" :value="id" :label="'业务组 #' + id" />
            </el-select>
            <div class="site-control-note site-control-note--field">
              员工 Web 新签和续签须明确选择业务组。其他分组渠道留空表示全部同步组。工程师本地授权不受影响。
            </div>
          </el-form-item>
          <el-checkbox v-if="form.scopeReviewRequired" v-model="form.confirmScope" :disabled="!form.healthy || !form.groupIds?.length">
            {{ form.approvedGroupIds.length ? '确认上述业务组范围' : '确认其他渠道允许全部同步组，员工 Web 暂不可签发' }}
          </el-checkbox>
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
          <el-alert v-if="form.restore" type="warning" :closable="false" title="该授权已撤销。确认重新授权后，员工或工程师将按所选时段重新获得权限。" />
          <el-form-item v-if="!form.id" label="授予对象">
            <el-radio-group v-model="form.target" @change="form.personId = ''; form.siteId = ''; form.tenantId = ''">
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
            <el-select v-model="form.channel" :disabled="Boolean(form.id)" @change="keepEligiblePerson">
              <el-option v-for="(label, value) in channels" :key="value" :value="value" :label="label" />
            </el-select>
          </el-form-item>
          <el-alert v-if="channelProblem" type="warning" :title="channelProblem.message" :closable="false" class="mb-4">
            <el-button v-if="channelProblem.configure" type="primary" link :disabled="loading" @click="wechatSite = selectedSite">打开微信配置</el-button>
            <el-button type="primary" link :loading="loading" @click="load">刷新站点状态</el-button>
          </el-alert>
          <el-alert v-if="form.target === 'customer' && selectedSite" :closable="false" type="info" :title="batchDescription">
            仅新增符合条件且无历史记录的员工。已撤销或过期的授权须单独办理，后续入职人员不会自动加入。
            <div>拟新增人员：{{ batchNames || '无' }}</div>
          </el-alert>
          <el-alert v-if="existingGrant" :closable="false" type="warning" title="该人员在本站已有此渠道的授权记录，请从原记录办理。">
            <el-button link type="primary" @click="edit('grant', existingGrant)">{{ existingGrant.active ? '编辑或续期' : '重新授权' }}</el-button>
          </el-alert>
          <el-form-item label="生效与到期（本地时间）" required>
            <el-date-picker v-model="form.period" type="datetimerange" start-placeholder="生效时间" end-placeholder="到期时间" />
          </el-form-item>
          <el-form-item v-if="form.id && selectedGrantPerson?.kind === 'engineer' && form.channel === 'web' && !form.webScope && selectedSite?.localWebScopeReady" label="授权模式">
            <el-checkbox v-model="form.convertToLocal">改为由夜莺本地分配权限</el-checkbox>
            <div class="site-control-note site-control-note--field">
              切换后，原 Web 会话失效。工程师重新进入后使用夜莺本地分配的角色与业务组权限。
            </div>
          </el-form-item>
          <el-alert v-if="form.accessState === 'employee-scope'" title="原员工范围不适用。请核对院方批准的业务组，勾选更新范围并重新确认。保存后须等待站点回执。" type="warning" :closable="false" />
          <el-form-item v-if="form.id && !localWebGrant" label="业务组范围">
            <el-checkbox v-model="form.updateScope">{{ grantPlan.individual ? '重新选择并确认此员工的业务组' : '更新为站点当前批准的全部业务组' }}</el-checkbox>
          </el-form-item>
          <el-form-item v-if="grantPlan.choosing" label="员工业务组" required>
            <el-select v-model="form.selectedGroupIds" multiple filterable clearable placeholder="至少选择一个已批准且已同步的业务组">
              <el-option v-for="id in grantPlan.available" :key="id" :value="id" :label="'业务组 #' + id" />
            </el-select>
            <div class="site-control-note site-control-note--field">本次只授予所选组。请核对员工在院端也有这些组的访问权限。</div>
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
            v-else-if="form.channel === 'web' && grantGroups.length"
            :title="(grantPlan.employee ? '员工 Web 授权 · ' : '旧版 Web 授权 · ') + grantGroups.length + ' 个业务组'"
            :description="'限以下院方批准的业务组 ' + (grantGroups.join('、') || '尚未同步')"
            type="info"
            :closable="false"
          />
          <div v-else-if="form.channel !== 'web'">获准业务组：{{ grantGroups.join('、') || '尚未同步' }}</div>
        </template>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="saveDisabled" @click="submit">{{ form.restore ? '重新授权' : '保存' }}</el-button>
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
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { useAppStore, useUserStore } from '@/pinia'
import EmployeeCredentialDialog from './employee-credential-dialog.vue'
import SiteCertificateDialog from './site-certificate-dialog.vue'
import NativeOIDCDialog from './native-oidc-dialog.vue'
import SiteVPNDialog from './site-vpn-dialog.vue'
import SiteWechatDrawer from './site-wechat-drawer.vue'
import VPNHub from './vpn-hub.vue'
import { useWechatBindings } from './wechat-bindings.js'
import { batchPlan, grantAccess, grantPeriod, impactSummary, siteImpact, webGrantPlan } from './access-review.js'
import { useEmployeeStatus } from './employee-status.js'
import { grantChannelProblem, siteAccessState, siteEnrollment, siteInput, siteProblem } from './site-onboarding.js'
import './site-control.scss'
import {
  deleteEmployee, deleteSite, deleteTenant, getCustomerVPN, getGrantHistory, getLocalMiniAccount, getPersonStatus, getSiteControl, getSiteOIDC,
  provisionSiteOIDC, saveAssignment, saveCustomerGrants, saveGrant, saveLocalMiniAccount, savePerson, saveSite, saveTenant, revokeGrant
} from '../api/site-control.js'

defineOptions({ name: 'SiteControlOperatorManage' })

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
const removing = ref('')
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
const now = ref(Date.now())
const overviewStale = ref(false)
const cleanup = ref({})
const cleanupNotice = computed(() => {
  const { pending, permission, ownership, unavailable } = cleanup.value
  const messages = [
    pending && `待处理 ${pending} 项`,
    permission && `权限不足 ${permission} 项，请检查 Keycloak 客户端或用户管理权限`,
    ownership && `归属待核对 ${ownership} 项，已保留远端对象`,
    unavailable && `暂时不可用 ${unavailable} 项`
  ].filter(Boolean)
  return messages.length ? 'Keycloak 清理中，' + messages.join('，') + '。系统会自动重试，详情见访问审计。' : ''
})
const vpnHub = ref(null)
const sitesById = computed(() => new Map(records.value.sites.map((site) => [site.id, site])))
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
let clockTimer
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
const { mobileLinks, querying, failed: bindingFailed, refreshBindings, unlinking, unlink } = useWechatBindings()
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
const { statuses: personStatuses, refresh: refreshStatus } = useEmployeeStatus(
  () => tab.value === 'people' && !loading.value
    ? employees.value.filter((row) => row.subject && !isLocalPerson(row.id)).map((row) => row.id)
    : [],
  getPersonStatus
)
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
const grantPlan = computed(() => webGrantPlan(form.value, selectedSite.value, selectedGrantPerson.value?.kind))
watch(() => [form.value.target, form.value.siteId, form.value.personId, form.value.channel, form.value.updateScope], () => {
  if (kind.value === 'grant') form.value.selectedGroupIds = []
})
const localWebGrant = computed(() => grantPlan.value.local)
const grantGroups = computed(() => grantPlan.value.groups)
const channelProblem = computed(() => {
  const site = selectedSite.value
  if (site?.healthy && grantPlan.value.employee && !site.scopeReviewRequired && !grantGroups.value.length) {
    if (grantPlan.value.choosing && grantPlan.value.available.length) return { message: '请从当前可选范围中至少选择一个业务组。' }
    const missing = !site.approvedGroupIds?.some(id => site.groupIds?.includes(id))
    return { message: missing ? '请先在客户站点编辑中明确选择院方批准且已同步的业务组。' : '请勾选更新业务组范围，并确认新的员工授权。' }
  }
  return grantChannelProblem(site, form.value.channel, grantGroups.value,
    form.value.channel === 'mobile' ? wechatEnabled.value : officialEnabled.value, localWebGrant.value)
})
const availablePeople = computed(() => records.value.people.filter((person) => {
  const site = selectedSite.value
  if (!person.active || !site || isLocalPerson(person.id) && form.value.channel !== 'mobile') return false
  if (person.kind === 'employee') return person.tenantId === site.tenantId && !person.passwordResetPending
  return records.value.assignments.some((assignment) => assignment.active && assignment.tenantId === site.tenantId &&
    assignment.personId === person.id && eligibleEngineers.value.has(assignment.adminUserId))
}))
const batch = computed(() => batchPlan(availablePeople.value, records.value.grants, form.value.siteId, form.value.channel))
const batchNames = computed(() => {
  const usernames = new Map(records.value.employeeOpenings.map((e) => [e.id, e.username]))
  return batch.value.add.map((p) => p.name + '（' + (usernames.get(p.id) || p.id.slice(-6)) + '）').join('、')
})
const batchDescription = computed(() => '新增 ' + batch.value.add.length + ' 人，跳过已有或过期 ' + batch.value.existing.length + ' 人、已撤销 ' + batch.value.revoked.length + ' 人')
const isCurrentEngineer = (person) => person.kind === 'engineer' && person.adminUserId === userStore.userInfo.ID
const selectedGrantPerson = computed(() => availablePeople.value.find((person) => person.id === form.value.personId))
const selfGrant = computed(() => selectedGrantPerson.value && isCurrentEngineer(selectedGrantPerson.value))
const existingGrant = computed(() => {
  const { id, target, siteId, personId, channel } = form.value
  if (kind.value !== 'grant' || id || target !== 'person' || !personId) return null
  return records.value.grants.find((g) => g.siteId === siteId && g.personId === personId && g.channel === channel)
})
const saveDisabled = computed(() => overviewStale.value || Boolean(existingGrant.value) ||
  (kind.value === 'grant' && form.value.target === 'customer' && !batch.value.add.length) ||
  (kind.value === 'assignment' && !assignmentChanged.value) ||
  (kind.value === 'grant' && (loading.value || Boolean(channelProblem.value) || selfGrant.value || (Boolean(form.value.id) && !selectedGrantPerson.value) ||
    (localWebGrant.value && !selectedSite.value?.localWebScopeReady))))

function keepEligiblePerson() {
  if (!selectedGrantPerson.value) form.value.personId = ''
}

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
  const status = personStatuses.value[row.id]
  if (status?.failed) return { label: '查询失败', tone: 'danger' }
  return EMPLOYEE_ACTIVATION[status?.activation] ?? { label: '查询中…', tone: 'info' }
}

function rosterLabel(row) {
  const checked = rosterLabels[isLocalPerson(row.id) ? localMiniAccount.value.roster : personStatuses.value[row.id]?.roster]
  if (checked) return checked
  if (!sitesByCustomer.value.has(row.tenantId)) return rosterLabels['no-site']
  if (!row.subject) return '待绑定'
  if (isLocalPerson(row.id)) return '状态未知'
  return personStatuses.value[row.id]?.failed ? '查询失败' : '查询中…'
}

function resetProblem(row) {
  if (overviewStale.value) return '刷新后重置'
  const site = sitesByCustomer.value.get(row.tenantId)
  if (!site) return ''
  if (!site.healthy) return '站点离线，暂不可重置'
  if (!site.employeeSessionRevocation) return '升级夜莺后可重置'
  return ''
}

function canResetPassword(row) {
  return Boolean(activationStatus(row).canReset)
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

function closeEditor(done) {
  if (!saving.value) done()
}

function refreshPage() {
  if (tab.value === 'vpn') vpnHub.value?.refresh()
  load()
  loadCustomerVPN()
}

async function refreshAccess() {
  if (checkingGrants || loading.value || saving.value || visible.value || wechatSite.value || document.hidden) return
  const request = overviewRequest
  checkingGrants = true
  try {
    const res = await getSiteControl(true)
    if (request !== overviewRequest || visible.value || wechatSite.value || (!['grants', 'sites'].includes(tab.value) && !cleanupNotice.value)) return
    overviewStale.value = res.code !== 0
    if (!overviewStale.value) applyOverview(res.data)
  } catch {
    if (request === overviewRequest) overviewStale.value = true
  } finally {
    checkingGrants = false
  }
}

function applyOverview(data) {
  cleanup.value = data.cleanup ?? {}
  records.value = Object.fromEntries(Object.keys(records.value).map((key) => [key, data[key] ?? []]))
  wechatEnabled.value = Boolean(data.wechatEnabled)
  officialEnabled.value = Boolean(data.officialEnabled)
  autoConnect.value = Boolean(data.autoConnect)
  certificateIssuance.value = Boolean(data.certificateIssuance)
  onboardingGuide.value = data.onboardingGuide ?? ''
  customerPortal.value = data.customerPortal ?? ''
  now.value = Date.now()
}

async function load() {
  const request = ++overviewRequest
  loading.value = true
  try {
    const res = await getSiteControl()
    if (request !== overviewRequest) return
    overviewStale.value = res.code !== 0
    if (overviewStale.value) return
    applyOverview(res.data)
    if (wechatEnabled.value && tab.value === 'people') void refreshBindings()
    if (wechatEnabled.value) await loadLocalMiniAccount(request)
    else localMiniAccount.value = null
  } catch {
    if (request === overviewRequest) overviewStale.value = true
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

async function removeRecord(type, row) {
  if (removing.value) return
  const site = type === 'site'
  const title = site ? '删除客户站点' : '删除客户员工'
  const customer = nameOf('tenants', row.tenantId)
  const count = records.value.grants.filter((grant) => grant.active &&
    (site ? grant.siteId === row.id : grant.personId === row.id)).length
  const effects = site
    ? '将移除站点接入配置及其绑定的离线 VPN，并清理本站专属的 Keycloak 客户端。保留客户、员工和派工。VPN 在线时无法删除。'
    : '将移出客户名册并结束客户门户会话，审计记录保留。' + (records.value.employeeOpenings.some((item) => item.id === row.id && item.state === 'ready')
        ? '核验归属后，将永久删除本系统开立的专属 Keycloak 账号。'
        : '仅移除本地关联，保留共享账号。')
  try {
    await ElMessageBox.confirm(
      `确认删除「${customer}」的${site ? '站点' : '员工'}「${row.name}」？将撤销 ${count} 项未撤销的授权。${effects}`,
      title, { type: 'warning', confirmButtonText: '确认删除', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  removing.value = row.id
  try {
    const res = await (site ? deleteSite(row) : deleteEmployee(row))
    if (res.code === 0) {
      ElMessage.success(site ? '站点已删除' : '员工已删除')
      await Promise.all([load(), site && loadCustomerVPN()])
    }
  } finally {
    removing.value = ''
  }
}

async function removeCustomer(customer) {
  if (deletingCustomer.value) return
  try {
    await ElMessageBox.confirm(
      `删除「${customer.name}」及其站点、客户人员、派工和访问授权？离线 VPN 配置也会移除。核验后将永久删除专属 Keycloak 客户端及本系统开立的专属员工账号，保留共享账号。`,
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
    form.value = { tenantId: row.id, expectedSiteVersion: sitesByCustomer.value.get(row.id)?.version ?? 0, adminUserIds: [...expectedAdminUserIds], expectedAdminUserIds }
  }
  if (type === 'site') {
    form.value.approvedGroupIds = [...(row.approvedGroupIds ?? [])]
    form.value.autoConnect = row.id ? Boolean(row.autoConnect) : autoConnect.value
  }
  if (type === 'grant') form.value.restore = Boolean(row.id && !row.active)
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
  person: ['confirmDeactivation', 'expectedSiteVersion', 'id', 'name', 'kind', 'tenantId', 'issuer', 'subject', 'localUsername', 'active'],
  localPerson: ['confirmDeactivation', 'expectedSiteVersion', 'personId', 'tenantId', 'localUsername', 'active'],
  assignment: ['tenantId', 'adminUserIds', 'expectedAdminUserIds', 'expectedSiteVersion'],
  grant: ['restore', 'selectedGroupIds', 'expectedSiteVersion', 'expectedGroups', 'personId', 'siteId', 'channel', 'startsAt', 'endsAt', 'grantId', 'expectedVersion', 'updateScope', 'webScope']
}

async function confirmChange(message, title) {
  try {
    await ElMessageBox.confirm(message, title, { type: 'warning', confirmButtonText: '确认', cancelButtonText: '取消' })
    return true
  } catch { return false }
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
    if (!selectedSite.value || !values.period?.length || !values.siteId || values.period[0] >= values.period[1] || values.period[1].getTime() <= Date.now() ||
      !(values.target === 'customer' ? values.tenantId : values.personId)) {
      ElMessage.warning('请选择站点、人员和有效的授权时间')
      return
    }
    const [start, end] = values.period
    values.expectedSiteVersion = selectedSite.value.version
    delete values.selectedGroupIds
    values.expectedGroups = localWebGrant.value ? [] : [...grantGroups.value]
    if (grantPlan.value.individual) {
      values.expectedGroups = [...grantPlan.value.available]
      values.selectedGroupIds = [...grantGroups.value]
    }
    Object.assign(values, { startsAt: start.toISOString(), endsAt: end.toISOString() })
    if (values.id) Object.assign(values, { grantId: values.id, expectedVersion: values.version })
    if (grantPlan.value.employee) values.webScope = ''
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
      const { tenantId, siteId, channel, startsAt, endsAt, expectedGroups, expectedSiteVersion, webScope } = values
      const expectedPeople = batch.value.add.map((p) => p.id)
      if (!await confirmChange(nameOf('tenants', tenantId) + ' · ' + channels[channel] + (channel === 'web' ? ' · 业务组 ' + expectedGroups.join('、') : '') + '。' + batchDescription.value + '。拟新增：' + batchNames.value, '确认批量新增授权')) return
      const res = await saveCustomerGrants({ tenantId, siteId, channel, startsAt, endsAt, expectedGroups, expectedSiteVersion, expectedPeople, webScope })
      if (res.code === 0) {
        ElMessage.success(`已授权 ${res.data.saved} 人，跳过 ${res.data.skipped} 人`)
        visible.value = false
        await load()
      }
      return
    }
    if (action === 'grant' && (grantPlan.value.employee || values.restore || values.convertToLocal || values.updateScope)) {
      const scope = localWebGrant.value ? '夜莺本地分配' : '业务组 ' + (values.selectedGroupIds ?? values.expectedGroups).join('、')
      const prior = records.value.grants.find((g) => g.id === values.id)
      const oldScope = prior?.webScope === SITE_LOCAL_WEB_SCOPE ? '夜莺本地分配' : '业务组 ' + (prior?.groupIds ?? []).join('、')
      const detail = nameOf('people', values.personId) + ' · ' + selectedSite.value.name + ' · ' + channels[values.channel] +
        (prior ? '。原范围为' + oldScope : '') + '。本次范围为' + scope + '。' + formatDate(values.startsAt) + ' 至 ' + formatDate(values.endsAt)
      if (!await confirmChange(detail, values.restore ? '确认重新授权' : '确认授权范围')) return
    }
    if (action === 'site' && values.id) {
      const prior = sitesById.value.get(values.id)
      if (!prior || prior.version !== values.version) return ElMessage.warning('站点已变更，请关闭并重新编辑')
      const impact = siteImpact(prior, values, records.value.grants)
      if (impact && !await confirmChange(impact, '确认站点变更')) return
      values.confirmRevocation = Boolean(impact)
    }
    if (['person', 'localPerson'].includes(action) && values.id && !values.active && records.value.people.find((p) => p.id === values.id)?.active) {
      const impact = impactSummary(records.value.grants.filter((g) => g.personId === values.id))
      values.expectedSiteVersion = sitesByCustomer.value.get(values.tenantId)?.version ?? 0
      values.confirmDeactivation = true
      if (!await confirmChange('停用后将无法访问该客户站点。' + impact, '确认停用账号')) return
    }
    if (action === 'assignment') {
      const removed = records.value.assignments.filter((a) => a.active && a.tenantId === values.tenantId && !values.adminUserIds.includes(a.adminUserId))
      if (removed.length) {
        const affected = records.value.grants.filter((g) => sitesById.value.get(g.siteId)?.tenantId === values.tenantId && removed.some((a) => a.personId === g.personId))
        if (!await confirmChange('结束派工：' + removed.map((a) => nameOf('people', a.personId)).join('、') + '。' + impactSummary(affected), '确认调整派工')) return
      }
    }
    const payload = action === 'site' ? { ...siteInput(values), expectedVersion: values.version, confirmRevocation: values.confirmRevocation, confirmScope: values.confirmScope } : Object.fromEntries(fields[action].filter((key) => values[key] !== undefined).map((key) => [key, values[key]]))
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
    const customer = nameOf('tenants', sitesById.value.get(row.siteId)?.tenantId)
    const identity = records.value.employeeOpenings.find((e) => e.id === row.personId)?.username || row.personId
    await ElMessageBox.confirm(`${customer} · ${identity} · ${formatDate(row.startsAt)} 至 ${formatDate(row.endsAt)}。撤销“${nameOf('people', row.personId)}”在“${nameOf('sites', row.siteId)}”的${channels[row.channel]}授权并结束其访问？`, '撤销授权', { type: 'warning' })
  } catch {
    return
  }
  const res = await revokeGrant(row)
  if (res.code === 0) {
    ElMessage.success('已撤销')
  }
  await load()
}

function syncClock() {
  now.value = Date.now()
  if (!document.hidden && ['sites', 'grants'].includes(tab.value)) refreshAccess()
}

let cached = false
onDeactivated(() => { cached = true })
onActivated(() => {
  if (cached) load()
  cached = false
})
onMounted(() => {
  document.addEventListener('visibilitychange', syncClock)
  load()
  loadCustomerVPN()
  clockTimer = window.setInterval(() => { now.value = Date.now() }, 1000)
  refreshTimer = window.setInterval(() => {
    if (tab.value === 'tenants') loadCustomerVPN()
    now.value = Date.now()
    if (['grants', 'sites'].includes(tab.value) || cleanupNotice.value) refreshAccess()
  }, 5000)
})
watch(tab, (value) => {
  if (value === 'tenants') loadCustomerVPN()
  if (['sites', 'people', 'grants', 'assignments'].includes(value)) load()
}, { flush: 'sync' })
onUnmounted(() => {
  document.removeEventListener('visibilitychange', syncClock)
  window.clearInterval(refreshTimer)
  window.clearInterval(clockTimer)
})
</script>
