import config from './config'
import { h } from 'vue'

// 统一导入el-icon图标
import * as ElIconModules from '@element-plus/icons-vue'
import svgIcon from '@/components/svgIcon/svgIcon.vue'

const createIconComponent = (name) => ({
  name: 'SvgIcon',
  render() {
    return h(svgIcon, {
      localIcon: name
    })
  }
})

// 只注册源码中的 SVG，组件和 <use> 共用同一份图标名称。
const registerIcons = (app) => {
  const icons = import.meta.glob(
    ['@/assets/icons/**/*.svg', '@/plugin/**/assets/icons/**/*.svg'],
    { query: '?raw', import: 'default', eager: true }
  )
  const ns = 'http://www.w3.org/2000/svg'
  const sprite = document.createElementNS(ns, 'svg')
  sprite.setAttribute('aria-hidden', 'true')
  sprite.style.display = 'none'
  const parser = new DOMParser()
  const allKeys = []
  for (const [path, source] of Object.entries(icons)) {
    let pluginName = ''
    if (path.startsWith('/src/plugin/')) {
      pluginName = `${path.split('/')[3]}-`
    }
    const iconName = path
      .split('/')
      .pop()
      .replace(/\.svg$/, '')
    // 如果iconName带空格则不加入到图标库中并且提示名称不合法
    if (iconName.indexOf(' ') !== -1) {
      console.error(`icon ${iconName}.svg includes whitespace in ${path}`)
      continue
    }
    const key = `${pluginName}${iconName}`
    const svg = parser.parseFromString(source, 'image/svg+xml').documentElement
    if (svg.localName !== 'svg') {
      console.error(`Invalid SVG icon: ${path}`)
      continue
    }
    const symbol = document.createElementNS(ns, 'symbol')
    symbol.id = key
    for (const { name, value } of svg.attributes) {
      if (!['id', 'width', 'height', 'xmlns'].includes(name)) {
        symbol.setAttribute(name, value)
      }
    }
    symbol.append(...svg.childNodes)
    sprite.append(symbol)
    const iconComponent = createIconComponent(key)
    config.logs.push({
      key: key,
      label: key
    })
    app.component(key, iconComponent)

    // 开发模式下列出所有 svg 图标，方便开发者直接查找复制使用
    allKeys.push(key)
  }
  document.body.prepend(sprite)

  import.meta.env.MODE == 'development' &&
    console.log(`所有可用的本地图标: ${allKeys.join(', ')}`)
}

export const register = (app) => {
  // 统一注册el-icon图标
  for (const iconName in ElIconModules) {
    app.component(iconName, ElIconModules[iconName])
  }
  app.component('SvgIcon', svgIcon)
  registerIcons(app)
  app.config.globalProperties.$GIN_VUE_ADMIN = config
}
