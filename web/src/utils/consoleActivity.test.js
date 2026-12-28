import assert from 'node:assert/strict'
import { test } from 'node:test'
import { watchConsoleActivity } from './consoleActivity.js'

const minute = 60000
const idle = 30 * minute
const start = Date.UTC(2026, 11, 22)
const defaults = { sessionId: 's1', idleRemainingMs: idle, sessionRemainingMs: 480 * minute }

function setup(t) {
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: start })
  const values = new Map()
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: k => values.get(k), setItem: (k, v) => values.set(k, v), removeItem: k => values.delete(k)
  } })
  t.after(() => {
    delete globalThis.window
    delete globalThis.document
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  })
  const tab = (session = defaults, callback) => {
    const listeners = new Map()
    const target = {
      addEventListener: (name, fn) => listeners.set(name, fn),
      removeEventListener: name => listeners.delete(name)
    }
    globalThis.window = target
    globalThis.document = target
    const reports = []
    const expired = []
    const watch = watchConsoleActivity(session, callback || (at => reports.push(at)), () => expired.push(Date.now()))
    return { watch, reports, expired, target, fire: (name, isTrusted = true) => listeners.get(name)?.({ isTrusted }) }
  }
  return { tab, tick: ms => t.mock.timers.tick(ms) }
}

test('passive polling, synthetic input, scroll restoration and tab visibility do not extend idle', t => {
  const { tab, tick } = setup(t)
  const page = tab()
  for (let n = 0; n < 29; n++) {
    tick(minute)
    page.watch.sync()
    page.fire('click', false)
    page.fire('scroll')
    page.fire('visibilitychange')
  }
  tick(minute - 1)
  assert.deepEqual(page.expired, [])
  tick(1)
  page.fire('keydown')
  assert.deepEqual(page.expired, [start + idle])
  assert.deepEqual(page.reports, [])
})

test('input alone keeps a form open and expiry follows the last gesture, not the report', async t => {
  const { tab, tick } = setup(t)
  const page = tab()
  for (const name of ['pointerdown', 'click', 'keydown', 'input', 'wheel', 'touchmove']) {
    tick(12 * minute)
    page.fire(name)
    tick(0)
    await Promise.resolve()
  }
  assert.equal(page.reports.length, 6)
  tick(5000)
  page.fire('keydown')
  tick(55000)
  await Promise.resolve()
  assert.equal(page.reports.at(-1), start + 72 * minute + 5000)
  tick(idle - 55001)
  assert.deepEqual(page.expired, [])
  tick(1)
  assert.equal(page.expired.length, 1)
})

test('tabs share only input from the same session and respect the absolute limit', t => {
  const { tab, tick } = setup(t)
  const a = tab()
  const b = tab()
  const other = tab({ ...defaults, sessionId: 's2' })
  const capped = tab({ ...defaults, sessionRemainingMs: 31 * minute })
  tick(29 * minute)
  a.fire('wheel')
  tick(minute)
  assert.equal(other.expired.length, 1)
  assert.equal(b.expired.length, 0)
  tick(minute)
  assert.equal(capped.expired.length, 1)
  tick(28 * minute)
  assert.equal(b.expired.length, 1)
  assert.deepEqual(b.reports, [])
})

test('waking up after the deadline cannot revive the session with the first click', t => {
  const { tab } = setup(t)
  const page = tab({ ...defaults, idleRemainingMs: 8000 })
  t.mock.timers.setTime(start + 9000)
  page.fire('click')
  assert.equal(page.expired.length, 1)
  assert.deepEqual(page.reports, [])
})

test('hidden page ignores input and stop releases timers and event handlers', t => {
  const { tab, tick } = setup(t)
  const page = tab()
  page.target.hidden = true
  page.fire('input')
  tick(2000)
  page.watch.stop()
  page.fire('keydown')
  tick(idle)
  assert.deepEqual(page.reports, [])
  assert.deepEqual(page.expired, [])
})
