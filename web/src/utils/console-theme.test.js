import { strict as assert } from 'node:assert'
import { test } from 'node:test'
import {
  consoleAppearanceDefaults,
  customConsoleColors,
  PRODUCT_PRIMARY_COLOR,
  restoreConsoleAppearance
} from './console-theme.js'

const LEGACY_PRIMARY_COLOR = '#3b82f6'

test('historical defaults migrate to the console palette and compact layout', () => {
  assert.deepEqual(restoreConsoleAppearance({
    primaryColor: LEGACY_PRIMARY_COLOR,
    layout_side_width: 256,
    layout_side_collapsed_width: 80,
    layout_side_item_height: 48
  }), consoleAppearanceDefaults)
})

test('explicit blue and other custom preferences survive subsequent logins', () => {
  const explicit = restoreConsoleAppearance({
    primaryColorMode: 'custom',
    primaryColor: LEGACY_PRIMARY_COLOR,
    layout_side_width: 256,
    darkMode: 'dark'
  })
  assert.equal(explicit.primaryColor, LEGACY_PRIMARY_COLOR)
  assert.equal(explicit.primaryColorMode, 'custom')
  assert.equal(explicit.layout_side_width, 256)
  assert.equal(explicit.darkMode, 'dark')

  const historical = restoreConsoleAppearance({ primaryColor: '#A8C8A8', layout_side_width: 230 })
  assert.equal(historical.primaryColor, '#a8c8a8')
  assert.equal(historical.primaryColorMode, 'custom')
  assert.equal(historical.layout_side_width, 230)
})

test('product mode and invalid saved colors fall back to the product palette', () => {
  for (const preferences of [
    { primaryColor: '#000000', primaryColorMode: 'product' },
    { primaryColor: '#bad', primaryColorMode: 'custom' },
    { primaryColor: null }
  ]) {
    const result = restoreConsoleAppearance(preferences)
    assert.equal(result.primaryColor, PRODUCT_PRIMARY_COLOR)
    assert.equal(result.primaryColorMode, 'product')
  }
})

test('legacy watermark settings are ignored when restoring console appearance', () => {
  const appearance = restoreConsoleAppearance({ show_watermark: true, darkMode: 'dark' })
  assert.equal(Object.hasOwn(appearance, 'show_watermark'), false)
  assert.equal(appearance.darkMode, 'dark')
})

test('very light and very dark custom colors get readable text treatments', () => {
  const light = customConsoleColors('#eeeeee', false)
  const dark = customConsoleColors('#111111', true)
  assert.equal(light['--gva-custom-on-accent'], '#000000')
  assert.equal(dark['--gva-custom-on-accent'], '#ffffff')
  assert.notEqual(light['--gva-custom-link'], '#eeeeee')
  assert.notEqual(dark['--gva-custom-link'], '#111111')
})
