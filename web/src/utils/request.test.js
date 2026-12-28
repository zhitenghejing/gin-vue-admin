import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { before, test } from 'node:test'
import { AxiosError } from 'axios'

let harness
let service

export const useUserStore = () => harness.user
export const emitter = {
  emit: (event, data) => harness.events.push({ event, data })
}
export const router = {
  replace: (route) => harness.routes.push(route)
}

before(async () => {
  const requestURL = new URL('./request.js', import.meta.url).href
  const mocks = {
    '@/pinia/modules/user': 'useUserStore',
    '@/utils/bus': 'emitter',
    '@/router/index': 'router as default'
  }
  const hooks = registerHooks({
    resolve(specifier, context, nextResolve) {
      const binding = mocks[specifier]
      if (context.parentURL === requestURL && binding) {
        const source = `export { ${binding} } from ${JSON.stringify(import.meta.url)}`
        return { url: `data:text/javascript,${encodeURIComponent(source)}`, shortCircuit: true }
      }
      return nextResolve(specifier, context)
    }
  })
  try {
    service = (await import('./request.js')).default
  } finally {
    hooks.deregister()
  }
})

const deniedMessage = '登录状态无效，请重新登录'

function mockRequests({ refreshError, retryFails = false } = {}) {
  let refreshFlight
  harness = {
    requests: [],
    events: [],
    routes: [],
    refreshCount: 0,
    clearCount: 0,
    user: {
      identityMode: true,
      token: 'expired-token',
      userInfo: { ID: 1 },
      RefreshIdentity() {
        refreshFlight ??= new Promise((resolve, reject) => {
          harness.refreshCount++
          setImmediate(() => {
            if (refreshError) {
              reject(refreshError)
              return
            }
            this.token = 'fresh-token'
            resolve()
          })
        }).finally(() => { refreshFlight = undefined })
        return refreshFlight
      },
      ExpireIdentity() {
        this.ClearStorage()
        harness.routes.push({ name: 'IdentityCallback' })
      },
      async ClearStorage() {
        harness.clearCount++
        this.token = ''
      }
    }
  }

  return (url = '/site-control/my-sites', config = {}) => service({
    url,
    method: 'get',
    baseURL: '/api',
    donNotShowLoading: true,
    ...config,
    headers: { 'x-test-caller': 'preserve', ...config.headers },
    adapter: async (request) => {
      const token = request.headers.get('x-token')
      harness.requests.push({
        url: request.url,
        method: request.method,
        params: request.params,
        data: request.data,
        token,
        userID: request.headers.get('x-user-id'),
        callerHeader: request.headers.get('x-test-caller')
      })
      if (token === 'fresh-token' && !retryFails) {
        return { status: 200, config: request, headers: {}, data: { code: 0 } }
      }
      throw new AxiosError('Request failed with status code 401', 'ERR_BAD_REQUEST', request, null, {
        status: 401,
        headers: {},
        data: { code: 7, msg: deniedMessage }
      })
    }
  })
}

test('retries a POST with renewed credentials and keeps its body, params and caller headers', async () => {
  const request = mockRequests()
  const url = '/authority/setRoleUsers'
  const params = { source: 'roles' }
  const data = { authorityId: 17, userIds: [4, 8] }

  assert.deepEqual(await request(url, {
    method: 'post',
    params,
    data,
    headers: { 'X-User-ID': '42' }
  }), { code: 0 })
  assert.equal(harness.refreshCount, 1)
  const preserved = { url, method: 'post', params, data: JSON.stringify(data), callerHeader: 'preserve' }
  assert.deepEqual(harness.requests, [
    { ...preserved, token: 'expired-token', userID: '42' },
    { ...preserved, token: 'fresh-token', userID: '1' }
  ])
  assert.deepEqual(harness.events, [])
})

test('retries concurrent 401 responses after the shared renewal', async () => {
  const request = mockRequests()

  const urls = ['/site-control/my-sites', '/user/getUserInfo']
  assert.deepEqual(await Promise.all(urls.map((url) => request(url))), [{ code: 0 }, { code: 0 }])
  assert.equal(harness.refreshCount, 1)
  for (const url of urls) {
    const tokens = harness.requests.filter((entry) => entry.url === url).map((entry) => entry.token)
    assert.deepEqual(tokens, ['expired-token', 'fresh-token'])
  }
  assert.deepEqual(harness.events, [])
})

for (const status of [401, 409]) {
  test(`rejected session (${status}) leaves the protected page once without a dialog`, async () => {
    const request = mockRequests({ refreshError: new AxiosError('denied', 'ERR_BAD_REQUEST', {}, null, { status }) })
    await Promise.all([assert.rejects(request()), assert.rejects(request('/user/getUserInfo'))])
    assert.equal(harness.refreshCount, 1)
    assert.equal(harness.requests.length, 2)
    assert.equal(harness.clearCount, 1)
    assert.deepEqual(harness.routes, [{ name: 'IdentityCallback' }])
    assert.deepEqual(harness.events, [])
  })
}

for (const status of [undefined, 429, 503]) {
  test(`transient renewal failure (${status ?? 'timeout'}) keeps the session without a dialog or replay`, async () => {
    const refreshError = new AxiosError('unavailable', 'ERR_NETWORK', {}, null, status && { status })
    const request = mockRequests({ refreshError })
    await assert.rejects(request('/save', { method: 'post' }), refreshError)
    assert.equal(harness.refreshCount, 1)
    assert.equal(harness.requests.length, 1)
    assert.equal(harness.clearCount, 0)
    assert.deepEqual(harness.routes, [])
    assert.deepEqual(harness.events, [])
  })
}

test('a renewed request returning 401 ends the session without a dialog or another retry', async () => {
  const request = mockRequests({ retryFails: true })
  await assert.rejects(request(), { status: 401 })
  assert.equal(harness.refreshCount, 1)
  assert.deepEqual(harness.requests.map((request) => request.token), ['expired-token', 'fresh-token'])
  assert.deepEqual(harness.routes, [{ name: 'IdentityCallback' }])
  assert.deepEqual(harness.events, [])
})

test('a legacy token rejection goes directly to login', async () => {
  const request = mockRequests()
  harness.user.identityMode = false
  await assert.rejects(request(), { status: 401 })
  assert.equal(harness.refreshCount, 0)
  assert.equal(harness.clearCount, 1)
  assert.deepEqual(harness.routes, [{ name: 'Login' }])
  assert.deepEqual(harness.events, [])
})

test('a silent identity probe cannot trigger another refresh or redirect', async () => {
  const request = mockRequests()
  await assert.rejects(request('/admin/auth/refresh', { skipIdentityRefresh: true, quietError: true }), { status: 401 })
  assert.equal(harness.refreshCount, 0)
  assert.equal(harness.clearCount, 0)
  assert.deepEqual(harness.events, [])
  assert.deepEqual(harness.routes, [])
})

test('a delayed rejection for an older retry leaves the current session intact', async () => {
  const request = mockRequests()
  harness.user.token = 'newer-token'
  await assert.rejects(request('/user/getUserInfo', { _identityRetry: true, headers: { 'x-token': 'old-token' } }), { status: 401 })
  assert.equal(harness.clearCount, 0)
  assert.deepEqual(harness.events, [])
  assert.deepEqual(harness.routes, [])
})

test('errors unrelated to login still reach the error dialog', async () => {
  mockRequests()
  await assert.rejects(service('/example', {
    baseURL: '/api',
    donNotShowLoading: true,
    adapter: async config => {
      throw new AxiosError('failed', 'ERR_BAD_RESPONSE', config, null, { status: 500 })
    }
  }), { status: 500 })
  assert.equal(harness.events.length, 1)
  assert.equal(harness.events[0].data.code, 500)
})
