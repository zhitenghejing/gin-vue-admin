import test from 'node:test'
import assert from 'node:assert/strict'
import { authorizedShortcuts } from './authorized-shortcuts.js'

const candidates = ['menu', 'api', 'authority', 'user'].map(path => ({ path }))
test('shortcuts follow nested navigation and hide unassigned or hidden ancestors', () => {
  const menus = [{ name: 'admin', children: [{ name: 'user' }] },
    { name: 'hidden', hidden: true, children: [{ name: 'api' }] },
    { name: 'menu', meta: { hidden: true } }]
  assert.deepEqual(authorizedShortcuts(candidates, menus), [{ path: 'user' }])
})
test('role switch, revocation and empty navigation never retain old shortcuts', () => {
  assert.deepEqual(authorizedShortcuts(candidates, [{ name: 'menu' }]), [{ path: 'menu' }])
  assert.deepEqual(authorizedShortcuts(candidates, [{ name: 'user' }]), [{ path: 'user' }])
  assert.deepEqual(authorizedShortcuts(candidates, []), [])
  assert.deepEqual(authorizedShortcuts(candidates), [])
})

test('reactive navigation recomputes shortcuts when authorization is replaced or removed', async () => {
  const { ref, computed } = await import('vue')
  const navigation = ref([{ name: 'admin', children: [{ name: 'menu' }, { name: 'api' }] }])
  const shortcuts = computed(() => authorizedShortcuts(candidates, navigation.value))
  assert.deepEqual(shortcuts.value.map(item => item.path), ['menu', 'api'])
  navigation.value = [{ name: 'user' }]
  assert.deepEqual(shortcuts.value.map(item => item.path), ['user'])
  navigation.value.splice(0)
  assert.deepEqual(shortcuts.value, [])
})
