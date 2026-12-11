const api = require('../../lib/api')

Page({
  data: { item: null, triggerTime: '', error: '', loading: false },

  onLoad(params) {
    const resource = params.resource === 'targets' ? 'targets' : 'alerts'
    if (params.ref) {
      this.path = '/alert-reference/' + encodeURIComponent(params.ref)
    } else if (params.site && /^\d+$/.test(params.id || '')) {
      this.path = '/sites/' + encodeURIComponent(params.site) + '/' + resource + '/' + params.id
    }
    this.load()
  },

  async load() {
    if (this.data.loading) return
    if (!this.path) { this.setData({ error: '资源链接无效' }); return }
    this.setData({ loading: true, error: '', item: null, triggerTime: '' })
    try {
      const session = await api.resume()
      if (!session.authenticated) throw new Error('请先登录小程序，再查看此资源')
      const item = await api.call(this.path)
      this.setData({ item, triggerTime: item.triggerTime ? new Date(item.triggerTime * 1000).toLocaleString() : '' })
    } catch (error) {
      this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
  },

  portal() { wx.reLaunch({ url: '/pages/portal/index' }) }
})
