import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { test } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import { createPinia } from 'pinia'
import { effectScope, nextTick, reactive } from 'vue'

// Exercise the App watcher and the real appearance store without a browser or an SSO server.
const route = reactive({ fullPath: '/layout/dashboard', matched: [{}], meta: {} })
const user = reactive({ token: 'signed-in' })
let app
export const useAppStore = () => app
export const useUserStore = () => user
export const useRoute = () => route

test('logout keeps the mounted console themed until navigation, then restores the public palette', async (t) => {
  const classes = new Set()
  const styles = new Map()
  globalThis.document = { documentElement: {
    classList: { toggle: (name, on) => on ? classes.add(name) : classes.delete(name) },
    style: { setProperty: (name, value) => styles.set(name, value), removeProperty: name => styles.delete(name) }
  } }
  const scope = effectScope()
  const pinia = createPinia()
  const component = new URL('../App.vue', import.meta.url).href
  const hooks = registerHooks({
    resolve(id, context, next) {
      if (context.parentURL === component) {
        if (id === '@/pinia' || id === 'vue-router') return { url: import.meta.url, shortCircuit: true }
        if (id === '@/utils/page' || id.endsWith('.vue') || id.startsWith('element-plus/')) {
          return { url: 'data:text/javascript,export default () => null', shortCircuit: true }
        }
      }
      if (id.startsWith('@/')) return { url: new URL('../' + id.slice(2) + '.js', import.meta.url).href, shortCircuit: true }
      return next(id, context)
    },
    load(url, context, next) {
      if (url !== component) return next(url, context)
      const { descriptor } = parse(readFileSync(new URL(url), 'utf8'))
      return { format: 'module', source: compileScript(descriptor, { id: 'app' }).content, shortCircuit: true }
    }
  })
  t.after(() => {
    hooks.deregister()
    scope.stop()
    app?.$dispose()
    delete globalThis.document
  })
  const store = await import('../pinia/modules/app.js')
  app = store.useAppStore(pinia)
  const { default: App } = await import(component)
  scope.run(() => App.setup({}, { expose() {} }))
  app.togglePrimaryColor('#b04080')
  await nextTick()
  assert.ok(classes.has('gva-console-theme'))
  assert.equal(styles.get('--gva-custom-accent'), '#b04080')
  assert.equal(styles.get('--gva-custom-accent-rgb'), '176, 64, 128')

  user.token = ''
  await nextTick()
  assert.ok(classes.has('gva-console-theme'), 'dashboard still mounted during the redirect')
  assert.equal(styles.get('--gva-custom-accent'), '#b04080')

  for (const meta of [{ consoleTheme: false }, { client: true }]) {
    route.meta = meta
    await nextTick()
    assert.ok(!classes.has('gva-console-theme'))
    assert.deepEqual([...styles.keys()], [], 'public pages use CSS defaults without inline color overrides')
    route.meta = {}
    await nextTick()
    assert.ok(classes.has('gva-console-theme'))
  }
})
