const api = require('../../lib/api')

Page({
  data: {
    session: null, sites: [], siteIndex: 0, resource: 'alerts',
    rows: [], bindingCode: '', hasMore: false, page: 1, loading: false, error: ''
  },

  onLoad() { this.refresh() },

  async refresh() {
    if (this.data.loading) return
    this.setData({ loading: true, error: '' })
    try {
      const session = await api.login()
      this.setData({ session })
      if (!session.bound) {
        this.setData({ sites: [], rows: [], hasMore: false })
        return
      }
      const previous = this.data.sites[this.data.siteIndex]?.siteId
      const sites = (await api.call('/sites')) || []
      const siteIndex = Math.max(0, sites.findIndex((site) => site.siteId === previous))
      this.setData({ sites, siteIndex, rows: [], hasMore: false, page: 1 })
      await this.loadRows(false)
    } catch (error) {
      this.setData({ error: error.message, rows: [], hasMore: false })
    } finally {
      this.setData({ loading: false })
    }
  },

  async loadRows(append) {
    const site = this.data.sites[this.data.siteIndex]
    if (!site) return
    if (site.state === 'offline' || site.state === 'syncing') {
      const error = site.state === 'offline' ? '站点暂不可用，请稍后刷新。' : '站点授权正在同步，请稍后刷新。'
      this.setData({ error, rows: [], hasMore: false })
      return
    }
    const page = append ? this.data.page + 1 : 1
    const result = await api.call('/sites/' + encodeURIComponent(site.siteId) + '/' + this.data.resource, 'GET', { page, limit: 25 })
    const rows = (append ? this.data.rows : []).concat(result.list || [])
    this.setData({ rows, page, hasMore: rows.length < result.total })
  },

  changeSite(event) {
    if (this.data.loading) return
    this.setData({ siteIndex: Number(event.detail.value) })
    this.reloadRows(false)
  },

  switchResource(event) {
    if (this.data.loading || event.currentTarget.dataset.resource === this.data.resource) return
    this.setData({ resource: event.currentTarget.dataset.resource })
    this.reloadRows(false)
  },

  more() { this.reloadRows(true) },

  async reloadRows(append) {
    if (this.data.loading) return
    this.setData({ loading: true, error: '', ...(!append ? { rows: [], hasMore: false, page: 1 } : {}) })
    try {
      await this.loadRows(append)
    } catch (error) {
      this.setData({ error: error.message, rows: [], hasMore: false })
    } finally {
      this.setData({ loading: false })
    }
  },

  codeChanged(event) { this.setData({ bindingCode: event.detail.value }) },

  copyBinding() { wx.setClipboardData({ data: this.data.session.bindingUrl }) },

  async bind() {
    if (this.data.loading || !this.data.bindingCode.trim()) return
    this.setData({ loading: true, error: '' })
    try {
      const session = await api.link(this.data.bindingCode.trim())
      this.setData({ session, bindingCode: '' })
    } catch (error) {
      this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
    if (this.data.session?.bound) this.refresh()
  },

  unbind() {
    wx.showModal({
      title: '解除微信绑定',
      content: '解绑后需要再次验证业务账号。',
      success: async ({ confirm }) => {
        if (!confirm) return
        try {
          await api.unlink()
          this.setData({ session: null, sites: [], rows: [] })
          this.refresh()
        } catch (error) {
          this.setData({ error: error.message })
        }
      }
    })
  },

  viewDetails(event) {
    const site = this.data.sites[this.data.siteIndex]
    const id = event.currentTarget.dataset.id
    if (!site || !id) return
    const query = ['site=' + encodeURIComponent(site.siteId), 'resource=' + this.data.resource, 'id=' + encodeURIComponent(id)].join('&')
    wx.navigateTo({ url: '/pages/alerts/index?' + query })
  }
})
