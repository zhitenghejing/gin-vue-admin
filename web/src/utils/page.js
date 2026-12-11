import { fmtTitle } from '@/utils/fmtRouterTitle'
import config from '@/core/config'
export default function getPageTitle(pageTitle, route, appName = config.appName) {
  if (pageTitle) {
    const title = fmtTitle(pageTitle, route)
    return `${title} - ${appName}`
  }
  return appName
}
