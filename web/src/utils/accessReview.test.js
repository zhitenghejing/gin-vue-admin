import test from 'node:test'
import assert from 'node:assert/strict'
import { useLocalWebScope, batchPlan, grantAccess, grantPeriod, impactSummary, siteImpact } from '../plugin/site-control/view/access-review.js'
import { grantChannelProblem } from '../plugin/site-control/view/site-onboarding.js'

const site = { id: 'a', autoConnect: true, consent: '旧约定', approvedGroupIds: [1, 2], healthy: true, gatewayHealthy: true, mobileEnabled: true }
const grants = [
  { personId: '1', siteId: 'a', channel: 'web', active: true, webScope: 'site-local' },
  { personId: '1', siteId: 'a', channel: 'mobile', active: true },
  { personId: '2', siteId: 'a', channel: 'web', active: false },
  { personId: '3', siteId: 'b', channel: 'web', active: true }
]

test('站点变更按人去重，只在修改批准范围时保留本地 Web', () => {
  assert.match(siteImpact(site, { ...site, consent: '新约定' }, grants), /旧约定.*新约定.*1 人的 2 项/)
  assert.match(siteImpact(site, { ...site, approvedGroupIds: [] }, grants), /全部已同步组.*1 人的 1 项授权（小程序/)
  assert.equal(siteImpact(site, { ...site, approvedGroupIds: [2, 1] }, grants), '')
  assert.match(impactSummary([grants[2]]), /没有/)
})

test('批量授权只添加该站点和渠道从未有过授权的员工', () => {
  const people = ['1', '2', '3', '4'].map((id) => ({ id, kind: id === '4' ? 'engineer' : 'employee' }))
  const plan = batchPlan(people, grants, 'a', 'web')
  assert.deepEqual(plan, { add: [people[2]], existing: [people[0]], revoked: [people[1]] })
})

test('按生效和到期瞬间更新时段，离线或未知时旧回执不能表示已同步', () => {
  const row = { ...grants[0], startsAt: '2026-01-01T00:00:00Z', endsAt: '2026-01-02T00:00:00Z', synced: true }
  assert.equal(grantPeriod(row, Date.parse(row.startsAt) - 1).label, '未生效')
  assert.equal(grantPeriod(row, Date.parse(row.startsAt)).label, '期限内')
  assert.equal(grantPeriod(row, Date.parse(row.endsAt)).label, '已过期')
  assert.equal(grantPeriod(grants[2], Date.now()).label, '已撤销')
  assert.match(grantAccess(row, site, true), /未知/)
  assert.match(grantAccess(row, { ...site, healthy: false }), /离线/)
  assert.match(grantAccess(row, { ...site, gatewayHealthy: false }), /网关/)
  assert.match(grantAccess({ ...row, mappingFailed: true }, site), /关联失败/)
})

test('复核前禁用中控范围，保留本地分配 Web 的例外', () => {
  const replaced = { ...site, scopeReviewRequired: true }
  assert.match(grantChannelProblem(replaced, 'mobile', [1], true).message, /重新确认/)
  assert.match(grantChannelProblem({ ...site, healthy: false }, 'web', [], true, true).message, /离线/)
  assert.equal(grantChannelProblem(replaced, 'web', [], true, true), null)
})

test('客户员工单人和批量授权使用中控范围，工程师仍可本地分配', () => {
  const form = { target: 'person', channel: 'web' }
  const employee = { kind: 'employee' }
  const engineer = { kind: 'engineer' }
  assert.equal(useLocalWebScope(form, employee, true), false)
  assert.equal(useLocalWebScope({ ...form, target: 'customer' }, engineer, true), false)
  assert.equal(useLocalWebScope(form, engineer, true), true)
  assert.equal(useLocalWebScope({ ...form, id: 'old' }, engineer, true), false)
  assert.equal(useLocalWebScope({ ...form, id: 'old', convertToLocal: true }, engineer, true), true)
  assert.equal(useLocalWebScope({ ...form, webScope: 'site-local' }, employee, true), false)
  assert.equal(useLocalWebScope({ ...form, channel: 'mobile' }, engineer, true), false)
  const current = { ...site, version: 4, readyVersion: 4, localWebScopeReady: true }
  assert.match(grantChannelProblem({ ...current, scopeReviewRequired: true }, 'web', [1], true).message, /重新确认/)
  assert.match(grantAccess(grants[0], current, false, employee), /业务组/)
  const row = { channel: 'web', accessState: 'syncing' }
  assert.match(grantAccess(row, current, false, employee), /权限未就绪/)
  assert.equal(grantAccess(row, { ...current, readyVersion: 3 }, false, employee), '待同步')
})
