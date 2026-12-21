import { test } from 'node:test'
import assert from 'node:assert/strict'
import { grantHint, shouldRefreshGrants } from '../plugin/site-control/view/grant-status.js'

const now = Date.now()
const pending = { state: 'syncing', pendingReason: 'grant-pending', endsAt: new Date(now + 60000).toISOString() }

test('仅等待版本或授权回执时有限刷新列表', () => {
  assert.equal(shouldRefreshGrants([pending], now, 11), true)
  assert.equal(shouldRefreshGrants([pending], now, 12), false)
  assert.equal(shouldRefreshGrants([pending], now + 60000, 0), false)
  assert.equal(shouldRefreshGrants([{ ...pending, pendingReason: 'version-pending' }], now, 0), true)
  for (const state of ['ready', 'offline', 'mapping-error', 'unauthorized']) {
    assert.equal(shouldRefreshGrants([{ ...pending, state }], now, 0), false)
  }
  for (const pendingReason of ['group-unavailable', 'local-scope-pending', undefined]) {
    assert.equal(shouldRefreshGrants([{ ...pending, pendingReason }], now, 0), false)
  }
})

test('区分网关故障和等待授权，过期、状态失效或旧版响应使用原提示', () => {
  assert.match(grantHint(pending, 'syncing'), /尚未确认/)
  assert.match(grantHint({ pendingReason: 'gateway-offline' }, 'offline'), /网关/)
  for (const state of ['expired', 'unknown']) {
    assert.equal(grantHint(pending, state, '原提示'), '原提示')
  }
  assert.equal(grantHint({}, 'syncing', '原提示'), '原提示')
})
