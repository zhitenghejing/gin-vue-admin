const { apiOrigin } = require('../../config')

Page({
  data: { src: '', error: '' },

  onLoad(options) {
    const origin = String(apiOrigin || '').replace(/\/$/, '')
    let src = ''
    try {
      src = decodeURIComponent(options.src || '')
    } catch {
      this.setData({ error: '账号登录地址无效，请返回后重试' })
      return
    }
    if (!origin.startsWith('https://') || !src.startsWith(origin + '/api/site-wechat/bind?')) {
      this.setData({ error: '账号登录地址无效，请返回后重试' })
      return
    }
    this.setData({ src })
  },

  receiveResult(event) {
    if (this.received) return
    const messages = event.detail?.data || []
    const receipt = messages.find((value) => /^[A-Za-z0-9_-]{43}$/.test(value?.receipt || ''))?.receipt
    if (!receipt) return
    this.received = true
    this.getOpenerEventChannel().emit('accountReceipt', receipt)
  },

  openFailed() {
    this.setData({ error: '无法打开账号登录页，请联系管理员检查小程序业务域名。' })
  }
})
