const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const test = require('node:test')
const vm = require('node:vm')

const receipt = 'a'.repeat(43)
const template = fs.readFileSync(path.join(__dirname, 'mini_handoff.go'), 'utf8')
const script = template.match(/<script nonce="\{\{\.Nonce\}\}">([\s\S]*?)<\/script>/)[1]

function openPage(window) {
  window.location ||= { hash: '#receipt=' + receipt }
  const timers = new Map()
  const listeners = new Map()
  const status = { textContent: '正在返回小程序…' }
  const button = { disabled: false }
  const sdk = { addEventListener: (name, callback) => listeners.set(name, callback) }
  const document = {
    getElementById: (id) => ({ status, back: button, 'wechat-sdk': sdk })[id],
    addEventListener: (name, callback) => listeners.set(name, callback),
  }
  vm.runInNewContext(script, {
    window,
    document,
    setTimeout(callback, delay) {
      const timer = Symbol()
      timers.set(timer, { callback, delay })
      return timer
    },
    clearTimeout: (timer) => timers.delete(timer),
  })
  function runTimer(delay) {
    const [timer, task] = [...timers].find(([, item]) => item.delay === delay)
    timers.delete(timer)
    task.callback()
  }
  return { status, button, listeners, runTimer }
}

test('returns the receipt through the native bridge when getEnv never calls back', () => {
  const calls = []
  const page = openPage({
    __wxjs_environment: 'miniprogram',
    wx: { miniProgram: { getEnv() {} } },
    WeixinJSBridge: {
      invoke(api, payload, callback) {
        assert.equal(api, 'invokeMiniProgramAPI')
        calls.push(payload.name)
        if (payload.name === 'postMessage') assert.equal(payload.arg.receipt, receipt)
        callback({ err_msg: 'invokeMiniProgramAPI:ok' })
      },
    },
  })
  page.runTimer(800)
  assert.deepEqual(calls, ['postMessage', 'navigateBack'])
})

test('provides a retry after the bridge stalls and handles a late bridge', () => {
  const window = {}
  const page = openPage(window)
  page.runTimer(800)
  page.runTimer(2500)
  assert.match(page.status.textContent, /重试/)
  assert.equal(page.button.disabled, false)

  const calls = []
  window.wx = { miniProgram: {
    getEnv: (callback) => callback({ miniprogram: true }),
    postMessage({ data }) { calls.push('post'); assert.equal(data.receipt, receipt) },
    navigateBack({ delta, fail }) { calls.push('back'); assert.equal(delta, 1); fail() },
  } }
  page.listeners.get('load')()
  assert.deepEqual(calls, ['post'])
  page.runTimer(400)
  assert.deepEqual(calls, ['post', 'back'])
  assert.match(page.status.textContent, /重试/)
  assert.equal(page.button.disabled, false)
})

test('the browser ignores a malformed receipt', () => {
  const page = openPage({ location: { hash: '#receipt=' + receipt + '&extra' } })
  assert.match(page.status.textContent, /已失效/)
  assert.equal(page.button.hidden, true)
})

test('a missing environment flag does not prevent the injected bridge from returning', () => {
  const calls = []
  const page = openPage({
    WeixinJSBridge: {
      invoke(api, payload, callback) {
        calls.push(payload.name)
        callback({ err_msg: api + ':ok' })
      },
    },
  })
  page.runTimer(800)
  assert.deepEqual(calls, ['postMessage', 'navigateBack'])
})

test('the native page returns from the trusted callback and delivers its receipt only once', () => {
  const origin = 'https://control.example'
  const source = fs.readFileSync(path.join(__dirname, '../../../miniapp/pages/account/index.js'), 'utf8')
  const events = []
  let page
  vm.runInNewContext(source, {
    require: () => ({ apiOrigin: origin }),
    Page: (definition) => { page = definition },
    clearTimeout,
    getCurrentPages: () => [page],
    wx: { navigateBack: ({ delta }) => events.push(['navigateBack', delta]) },
  })
  page.setData = () => {}
  page.getOpenerEventChannel = () => ({ emit: (name, value) => events.push([name, value]) })
  page.onLoad({ src: encodeURIComponent(origin + '/api/site-wechat/bind?channel=mobile') })

  const finish = (src) => page.loaded({ detail: { src } })
  const callback = '/api/site-wechat/bind/handoff#receipt=' + receipt
  finish('https://other.example' + callback)
  finish(origin + callback + 'extra')
  assert.deepEqual(events, [])
  finish(origin + callback)
  finish(origin + callback)
  page.receiveResult({ detail: { data: [{ receipt }] } })
  assert.deepEqual(events, [['accountReceipt', receipt], ['navigateBack', 1]])
})

test('native recovery waits for browser confirmation and exchanges only once without a bridge', async () => {
  const apiOrigin = 'https://control.example'
  const ticket = 't'.repeat(43)
  const proof = 'p'.repeat(43)
  let page, timer, receiveTicket, confirmed = false
  const events = []
  const source = fs.readFileSync(path.join(__dirname, '../../../miniapp/pages/account/index.js'), 'utf8')
  vm.runInNewContext(source, {
    require: () => ({ apiOrigin, resumeSSO: async (value, offered) => {
      assert.equal(value, ticket)
      return offered ? { confirmed } : { proof }
    } }),
    Page: (definition) => { page = definition },
    getCurrentPages: () => [page],
    setTimeout: (fn) => { timer = fn; return 1 },
    clearTimeout: () => { timer = null },
    wx: { navigateBack: () => events.push('back') },
  })
  page.setData = (fields) => Object.assign(page.data, fields)
  page.getOpenerEventChannel = () => ({
    on(name, handler) { assert.equal(name, 'accountTicket'); receiveTicket = handler },
    emit(name, value) { events.push([name, value]) },
  })
  page.onLoad({ src: encodeURIComponent(apiOrigin + '/api/site-wechat/bind?channel=mobile') })
  receiveTicket(ticket)
  await timer()
  await timer()
  assert.equal(page.data.src, apiOrigin + '/api/site-wechat/bind/resume#proof=' + proof)
  await timer()
  assert.deepEqual(events, [])
  confirmed = true
  await timer()
  page.receiveResult({ detail: { data: [{ receipt }] } })
  assert.deepEqual(events, [['accountReceipt', proof], 'back'])
  assert.equal(timer, null)
})
