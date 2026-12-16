import { test } from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { effectScope, nextTick, ref } from 'vue'
import { useEmployeeStatus } from '../plugin/site-control/view/employee-status.js'

function roster(t, read) {
  const ids = ref([])
  const scope = effectScope()
  t.after(() => scope.stop())
  const state = scope.run(() => useEmployeeStatus(() => ids.value, read))
  return { ids, ...state }
}

const active = { code: 0, data: { activation: 'active', roster: 'synced' } }

test('进入人员页和刷新时自动查询，限制同时访问身份中心的请求数', async (t) => {
  let running = 0
  let peak = 0
  let calls = 0
  const { ids, statuses } = roster(t, async () => {
    calls++
    peak = Math.max(peak, ++running)
    await Promise.resolve()
    running--
    return active
  })
  assert.equal(calls, 0)
  ids.value = Array.from({ length: 30 }, (_, i) => String(i))
  await setImmediate()
  assert.equal(peak, 4)
  assert.equal(calls, 30)
  assert.deepEqual(statuses.value['29'], active.data)
  ids.value = [...ids.value]
  await setImmediate()
  assert.equal(calls, 60)
  assert.deepEqual(statuses.value['0'], active.data)
})

test('切换客户后忽略旧请求，单人失败可重试且不影响其他行', async (t) => {
  let old
  let attempt = 0
  const { ids, statuses, refresh } = roster(t, async (id, signal) => {
    if (id === 'old') return new Promise((resolve) => { old = { signal, resolve } })
    if (id === 'retry' && !attempt++) throw new Error('offline')
    if (id === 'failed') return { code: 7 }
    return active
  })
  ids.value = ['old']
  await nextTick()
  ids.value = ['new', 'retry', 'failed']
  await setImmediate()
  assert.equal(old.signal.aborted, true)
  old.resolve(active)
  await setImmediate()
  assert.equal(statuses.value.old, undefined)
  assert.deepEqual(statuses.value.new, active.data)
  assert.equal(statuses.value.retry.failed, true)
  assert.equal(statuses.value.failed.failed, true)
  await refresh('retry')
  assert.deepEqual(statuses.value.retry, active.data)
})
