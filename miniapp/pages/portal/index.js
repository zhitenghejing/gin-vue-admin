const api = require('../../lib/api')

Page({
  data: {
    account: null, sites: [], siteIndex: 0, resource: 'alerts',
    rows: [], hasMore: false, page: 1, loading: false, error: ''
  },

  onLoad() { this.wechatLogin(true) },

  showAccount(value) {
    const account = value?.authenticated
      ? { username: value.username, wechatBound: value.wechatBound, method: value.method }
      : null
    this.setData({ account })
  },

  clearAccount() {
    this.setData({ account: null, sites: [], rows: [], hasMore: false })
  },

  async wechatLogin(silent = false) {
    if (this.data.loading) return
    this.setData({ loading: true, error: '' })
    try {
      const session = await (silent === true ? api.resume() : api.login())
      this.showAccount(session)
      if (session.authenticated) await this.updateSites()
      else if (silent !== true) this.setData({ error: '首次使用请先用账号密码登录，再绑定微信。' })
    } catch (error) {
      if (silent !== true || error.status === 403) this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
  },

  async accountLogin() {
    if (this.data.loading) return
    this.setData({ loading: true, error: '' })
    try {
      const { ticket, loginUrl } = await api.startSSO()
      await new Promise((resolve, reject) => wx.navigateTo({
        url: '/pages/account/index?src=' + encodeURIComponent(loginUrl),
        events: { accountReceipt: (receipt) => this.completeLogin(ticket, receipt) },
        success: ({ eventChannel }) => {
          eventChannel.emit('accountTicket', ticket)
          resolve()
        },
        fail: () => reject(new Error('无法打开账号登录页'))
      }))
    } catch (error) {
      this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
  },

  async completeLogin(ticket, receipt) {
    this.setData({ loading: true, error: '' })
    try {
      const session = await api.exchangeSSO(ticket, receipt)
      this.showAccount(session)
      await this.updateSites()
    } catch (error) {
      this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
  },

  async updateSites() {
    const previous = this.data.sites[this.data.siteIndex]?.siteId
    const sites = (await api.call('/sites')) || []
    const siteIndex = Math.max(0, sites.findIndex((site) => site.siteId === previous))
    this.setData({ sites, siteIndex, rows: [], hasMore: false, page: 1 })
    await this.loadRows(false)
  },

  async refresh() {
    if (this.data.loading) return
    this.setData({ loading: true, error: '' })
    try {
      await this.updateSites()
    } catch (error) {
      if (error.status === 401) this.clearAccount()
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

  bind() { this.confirmBinding(true) },

  unbind() { this.confirmBinding(false) },

  confirmBinding(bind) {
    if (this.data.loading) return
    if (this.data.account?.method !== 'sso') {
      this.accountLogin()
      return
    }
    wx.showModal({
      title: bind ? '绑定微信' : '解除微信绑定',
      content: bind ? '将当前微信绑定到账号 ' + this.data.account.username : '解绑后需要使用账号密码登录。',
      success: async ({ confirm }) => {
        if (!confirm || this.data.loading) return
        this.setData({ loading: true, error: '' })
        let reauthenticate = false
        try {
          this.showAccount(await (bind ? api.link() : api.unlink()))
        } catch (error) {
          if (error.status === 401) this.clearAccount()
          reauthenticate = error.status === 403
          this.setData({ error: error.message })
        } finally {
          this.setData({ loading: false })
        }
        if (reauthenticate) this.accountLogin()
      }
    })
  },

  async logout() {
    if (this.data.loading) return
    this.setData({ loading: true, error: '' })
    try {
      await api.logout()
      this.clearAccount()
    } catch (error) {
      if (error.status === 401) this.clearAccount()
      this.setData({ error: error.message })
    } finally {
      this.setData({ loading: false })
    }
  },

  viewDetails(event) {
    const site = this.data.sites[this.data.siteIndex]
    const id = event.currentTarget.dataset.id
    if (!site || !id) return
    const query = ['site=' + encodeURIComponent(site.siteId), 'resource=' + this.data.resource, 'id=' + encodeURIComponent(id)].join('&')
    wx.navigateTo({ url: '/pages/alerts/index?' + query })
  }
})
