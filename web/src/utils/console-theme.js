// 仅用于识别未标记颜色模式的历史默认值。
const LEGACY_PRIMARY_COLOR = '#3b82f6'
export const PRODUCT_PRIMARY_COLOR = '#6c53b1'

export const consoleAppearanceDefaults = {
  weakness: false,
  grey: false,
  primaryColor: PRODUCT_PRIMARY_COLOR,
  primaryColorMode: 'product',
  showTabs: true,
  darkMode: 'auto',
  layout_side_width: 192,
  layout_side_collapsed_width: 56,
  layout_side_item_height: 36,
  side_mode: 'normal',
  transition_type: 'slide',
  global_size: 'default'
}

export function normalizePrimaryColor(value) {
  return typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value)
    ? value.toLowerCase()
    : null
}

export function restoreConsoleAppearance(preferences) {
  const appearance = { ...consoleAppearanceDefaults }
  if (!preferences || typeof preferences !== 'object') return appearance

  for (const key of Object.keys(appearance)) {
    if (preferences[key] !== undefined) appearance[key] = preferences[key]
  }

  const color = normalizePrimaryColor(preferences.primaryColor)
  const legacy = !['product', 'custom'].includes(preferences.primaryColorMode)
  const custom = color && (preferences.primaryColorMode === 'custom' ||
    (legacy && color !== LEGACY_PRIMARY_COLOR))
  appearance.primaryColor = custom ? color : PRODUCT_PRIMARY_COLOR
  appearance.primaryColorMode = custom ? 'custom' : 'product'

  if (legacy) {
    const legacyDimensions = {
      layout_side_width: 256,
      layout_side_collapsed_width: 80,
      layout_side_item_height: 48
    }
    for (const [key, legacyDefault] of Object.entries(legacyDimensions)) {
      if (Number(preferences[key]) === legacyDefault) appearance[key] = consoleAppearanceDefaults[key]
    }
  }

  return appearance
}

function rgb(hex) {
  return hex.slice(1).match(/../g).map((channel) => Number.parseInt(channel, 16))
}

function luminance(hex) {
  const channels = rgb(hex).map((channel) => {
    const value = channel / 255
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  })
  return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722
}

function contrast(color, background) {
  const first = luminance(color)
  const second = luminance(background)
  return (Math.max(first, second) + 0.05) / (Math.min(first, second) + 0.05)
}

function mix(color, target, weight) {
  const end = rgb(target)
  return '#' + rgb(color).map((channel, index) =>
    Math.round(channel * (1 - weight) + end[index] * weight).toString(16).padStart(2, '0')
  ).join('')
}

export function customConsoleColors(accent, isDark) {
  const canvas = isDark ? '#0c0c0e' : '#fcfcfd'
  const surface = isDark ? '#1b1b1d' : '#f7f7f8'
  const text = isDark ? '#f2f2f2' : '#0c1018'
  const activeBackground = mix(surface, accent, isDark ? 0.24 : 0.10)
  let link = accent
  for (let step = 1; step <= 10; step++) {
    if ([canvas, surface, activeBackground].every((background) => contrast(link, background) >= 4.5)) break
    link = mix(accent, text, step / 10)
  }
  return {
    '--gva-custom-accent': accent,
    '--gva-custom-accent-rgb': rgb(accent).join(', '),
    '--gva-custom-on-accent': contrast(accent, '#ffffff') >= 4.5 ? '#ffffff' : '#000000',
    '--gva-custom-link': link,
    '--gva-custom-active-bg': activeBackground
  }
}
