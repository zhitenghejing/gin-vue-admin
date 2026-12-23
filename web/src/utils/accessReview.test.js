import test from 'node:test'
import assert from 'node:assert/strict'
import { batchPlan, grantAccess, grantPeriod, impactSummary, siteImpact } from '../plugin/site-control/view/access-review.js'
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
  assert.match(siteImpact(site, { ...site, approvedGroupIds: [] }, grants), /1 人的 1 项授权（小程序/)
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

test('本地模式仅限工程师，员工历史记录须明确重新确认', async () => {
  const { webGrantPlan } = await import('../plugin/site-control/view/access-review.js')
  const ready = { ...site, localWebScopeReady: true, groupIds: [1, 3] }
  const form = { channel: 'web', target: 'person' }
  assert.equal(webGrantPlan(form, ready, 'engineer').local, true)
  for (const target of ['person', 'customer']) {
    const employee = { ...form, target, selectedGroupIds: [1] }
    const plan = webGrantPlan(employee, ready, 'employee')
    assert.equal(plan.local, false)
    assert.deepEqual(plan.groups, [1])
    assert.deepEqual(webGrantPlan(employee, { ...ready, approvedGroupIds: [] }, 'employee').groups, [])
    assert.deepEqual(webGrantPlan(employee, { ...ready, scopeReviewRequired: true }, 'employee').groups, [])
  }
  const prior = { ...form, id: 'history', webScope: 'site-local' }
  assert.deepEqual(webGrantPlan(prior, ready, 'employee').groups, [])
  assert.deepEqual(webGrantPlan({ ...prior, updateScope: true, selectedGroupIds: [1] }, ready, 'employee').groups, [1])
  assert.match(grantAccess({ ...prior, accessState: 'employee-scope', synced: true }, ready, false), /确认/)
})

test('逐人选择与完整清单分离，续签、批量和改组不混用范围', async () => {
  const { webGrantPlan } = await import('../plugin/site-control/view/access-review.js')
  const ready = { ...site, groupIds: [1, 2, 3], localWebScopeReady: true }
  const person = { channel: 'web', target: 'person', personId: 'employee' }
  const plan = fields => webGrantPlan({ ...person, ...fields }, ready, 'employee')
  assert.deepEqual(plan({}).groups, [])
  assert.deepEqual(plan({ selectedGroupIds: [2] }).groups, [2])
  assert.deepEqual(plan({ selectedGroupIds: [2] }).available, [1, 2])
  assert.deepEqual(plan({ selectedGroupIds: [2, 3] }).groups, [])
  assert.deepEqual(plan({ selectedGroupIds: [2, 2] }).groups, [])
  assert.deepEqual(plan({ target: 'customer', selectedGroupIds: [2] }).groups, [1, 2])
  assert.deepEqual(plan({ id: 'old', groupIds: [1], restore: true }).groups, [1])
  assert.deepEqual(plan({ id: 'old', groupIds: [1, 2], updateScope: true, selectedGroupIds: [1] }).groups, [1])
  assert.deepEqual(plan({ id: 'old', webScope: 'site-local', updateScope: true }).groups, [])
})

test('清空批准组按渠道说明，撤销按本站有效记录去重，合并关键变更不能承诺保留', () => {
  const existing = [...grants,
    { personId: '1', siteId: 'a', channel: 'notify', active: true },
    { personId: '2', siteId: 'a', channel: 'web', active: true }
  ]
  const empty = { ...site, approvedGroupIds: [] }
  const message = siteImpact(site, empty, existing)
  assert.doesNotMatch(message, /新范围「全部已同步组」/)
  assert.match(message, /员工 Web 不可新签或续签/)
  assert.match(message, /小程序和告警通知.*全部已同步组/)
  assert.match(message, /工程师.*本地.*不变/)
  assert.match(message, /2 人的 3 项授权（Web 1 项、小程序 1 项、告警通知 1 项）/)
  const combined = siteImpact(site, { ...empty, consent: '新约定' }, existing)
  assert.match(combined, /员工 Web 不可新签或续签/)
  assert.match(combined, /2 人的 4 项授权/)
  assert.doesNotMatch(combined, /本地.*不变/)
  assert.match(siteImpact(empty, site, []), /原批准组「未指定」.*新批准组「1、2」/)
  assert.match(siteImpact(site, empty, []), /没有需要撤销/)
})
