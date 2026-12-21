// Filter against current navigation, respecting hidden ancestors.
export function authorizedShortcuts(shortcuts, menus = []) {
  const names = new Set()
  const visit = (items) => {
    for (const item of items) {
      if (item.hidden || item.meta?.hidden) continue
      names.add(item.name)
      visit(item.children || [])
    }
  }
  visit(menus)
  return shortcuts.filter((item) => names.has(item.path))
}
