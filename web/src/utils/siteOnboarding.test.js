import { test } from 'node:test'
import assert from 'node:assert/strict'
import { codeNotice, siteAccessState, shouldIssueOnOpen, siteEnrollment, siteInput, siteProblem } from '../plugin/site-control/view/site-onboarding.js'

const site = {
  id: 'business', tenantId: 'tenant', name: '本地夜莺', consent: '经批准的范围',
  autoConnect: true, localOrigin: 'http://192.168.0.30:17000',
  vpnSiteId: 'tunnel', tunnelAddress: '10.10.12.4',
  remoteOrigin: 'https://night.example.test', agentFingerprint: 'a'.repeat(64), gatewayFingerprint: 'b'.repeat(64),
  oidcReady: true, healthy: true, gatewayHealthy: true, version: 7, readyVersion: 7,
  accessExpiresAt: '2099-01-02T00:00:00Z', approvedGroupIds: [1], mobileEnabled: true, notifyEnabled: false
}

test('自动模式允许院内 HTTP，编辑也不提交云端管理的地址和证书', () => {
  assert.equal(siteProblem(site), '')
  assert.deepEqual(siteInput(site), {
    id: site.id, tenantId: site.tenantId, name: site.name, consent: site.consent,
    autoConnect: true, localOrigin: site.localOrigin, approvedGroupIds: [1], mobileEnabled: true, notifyEnabled: false
  })
  for (const localOrigin of ['', 'http://www.example.test', 'https://8.8.8.8', 'http://10.0.0.1/path', 'http://127.0.0.1', 'http://10.0.0.3:0', 'http://10.0.0.3:65536', 'http://10.0.0.299']) {
    assert.match(siteProblem({ ...site, localOrigin }), /院内夜莺地址/)
  }
  for (const localOrigin of ['https://172.16.1.1:443/', 'http://10.0.1.1', 'http://172.31.0.5']) {
    assert.equal(siteProblem({ ...site, localOrigin }), '')
  }
})

test('手动模式保留 HTTPS 及两份指纹，切换方式不携带院内地址', () => {
  const manual = { ...site, autoConnect: false }
  assert.equal(siteInput(manual).agentFingerprint, site.agentFingerprint)
  assert.equal(siteInput(manual).remoteOrigin, site.remoteOrigin)
  assert.equal('localOrigin' in siteInput(manual), false)
  assert.match(siteProblem({ ...manual, remoteOrigin: site.localOrigin }), /HTTPS/)
})

test('接入码使用 VPN 标识，诊断区分配对、名册、网关和续签', () => {
  const state = (fields) => siteAccessState({ ...site, ...fields }).label
  assert.equal(siteEnrollment(site).id, 'tunnel')
  assert.equal(siteEnrollment(site).name, site.name)
  assert.equal(siteEnrollment(site).autoConnect, true)
  assert.equal(state({ vpnSiteId: '' }), '待配置 VPN')
  assert.equal(state({ oidcReady: false }), '网关待注册')
  assert.equal(state({ oidcReady: false, accessExpiresAt: null }), '待配对')
  assert.equal(state({ accessExpiresAt: null }), '待配对')
  assert.equal(state({ accessExpiresAt: '2020-10-21T00:00:00Z' }), '证书已过期')
  assert.equal(state({ ingressCaExpiresAt: new Date(Date.now() + 86400000).toISOString() }), '根证书将到期')
  assert.equal(state({ healthy: false }), '同步离线')
  assert.equal(state({ readyVersion: 5 }), '待同步')
  assert.equal(state({ gatewayHealthy: false }), '网关未就绪')
  assert.equal(state({}), '已就绪')
})

test('新建站点复用纯 VPN 时发业务码，打开详情不自动替换未使用码或现有身份', () => {
  const fresh = siteEnrollment(site, true)
  const prior = { available: true, autoConnect: true, enrolled: true }
  assert.equal(shouldIssueOnOpen(fresh, prior), true)
  assert.equal(shouldIssueOnOpen(fresh, { ...prior, enrolled: false }), true)
  assert.equal(shouldIssueOnOpen(siteEnrollment(site), prior), false)
  assert.equal(shouldIssueOnOpen(fresh, { ...prior, codeExpiresAt: '2099-01-01' }), false)
  assert.equal(shouldIssueOnOpen(fresh, { ...prior, accessExpiresAt: '2099-01-01' }), false)
  assert.equal(shouldIssueOnOpen(fresh, { ...prior, available: false }), false)
  assert.equal(shouldIssueOnOpen(fresh, { ...prior, autoConnect: false }), false)
  assert.equal(shouldIssueOnOpen(fresh, null), false)
  assert.equal(shouldIssueOnOpen({ autoIssue: true }, { available: true, enrolled: false }), true)
})

test('接入码过期、被替换或配对后均停止展示，网络暂不可用仍会到期', () => {
  const now = Date.parse('2026-01-01T00:00:00Z')
  const activation = { expiresAt: '2026-01-01T00:10:00Z' }
  assert.equal(codeNotice(null, {}, now), '')
  assert.equal(codeNotice(activation, null, now), '')
  assert.equal(codeNotice(activation, { codeExpiresAt: activation.expiresAt }, now), '')
  assert.match(codeNotice(activation, null, now + 600000), /过期/)
  assert.match(codeNotice(activation, { codeExpiresAt: '2026-01-01T00:11:00Z' }, now), /替换/)
  assert.match(codeNotice(activation, { accessExpiresAt: '2026-02-01' }, now), /配对成功/)
  assert.doesNotMatch(codeNotice({ ...activation, previous: '2026-02-01' }, { accessExpiresAt: '2026-02-01' }, now), /配对成功/)
})

