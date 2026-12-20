import test from 'node:test'
import assert from 'node:assert/strict'
import { channelDraft, channelPayload, channelSettingsState } from '../plugin/site-control/view/wechat-settings.js'

test('editing an app never copies a secret; changing the AppID needs a fresh secret', () => {
  const app = { appId: 'wx1234567890abcdef', hasSecret: true, enabled: true, secret: 'must not copy' }
  const draft = channelDraft(app)
  assert.equal(draft.secret, '')
  assert.deepEqual(channelPayload(draft, 4, false), {
    appId: app.appId, enabled: true, version: 4, originalAppId: app.appId
  })
  draft.appId = 'wx1234567890abcdee'
  assert.throws(() => channelPayload(draft, 4, false), /AppSecret/)
  draft.secret = 'a'.repeat(32)
  assert.equal(channelPayload(draft, 4, false).secret, draft.secret)
})
test('official account editor isolates templates and rejects duplicates', () => {
  const original = { appId: 'wx1234567890abcdef', enabled: true, hasSecret: true, label: '服务号',
    miniAppId: 'wxabcdef1234567890', templates: [{ id: 'id', summaryField: 'thing1', includeRuleName: false }] }
  const draft = channelDraft(original)
  draft.templates[0].summaryField = 'thing3'
  assert.equal(original.templates[0].summaryField, 'thing1')
  assert.equal(channelPayload(draft, 1, true).templates[0].summaryField, 'thing3')
  draft.templates.push({ ...draft.templates[0] })
  assert.throws(() => channelPayload(draft, 1, true), /重复/)
})

test('unavailable settings routes differ from disabled channels and transient failures', () => {
  const disabled = { enabled: false, apps: [] }
  assert.deepEqual(channelSettingsState({ status: 'fulfilled', value: { code: 0, data: disabled } }),
    { data: disabled, unavailable: false })
  for (const status of [401, 403, 404, 503]) {
    assert.deepEqual(channelSettingsState({ status: 'rejected', reason: { response: { status } } }),
      { data: null, unavailable: status === 404 })
  }
  assert.deepEqual(channelSettingsState({ status: 'fulfilled', value: { code: 7 } }), { data: null, unavailable: false })
})
