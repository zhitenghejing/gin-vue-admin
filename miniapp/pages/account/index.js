const { apiOrigin } = require('../../config')
const { resumeSSO } = require('../../lib/api')
const loginSecret = /^[A-Za-z0-9_-]{43}$/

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
    this.handoffPrefix = origin + '/api/site-wechat/bind/handoff#receipt='
    this.resumeURL = origin + '/api/site-wechat/bind/resume#proof='
    this.getOpenerEventChannel().on?.('accountTicket', (ticket) => this.startResume(ticket))
    this.setData({ src })
  },

  loaded(event) {
    const src = event.detail?.src
    if (!this.handoffPrefix || typeof src !== 'string' || !src.startsWith(this.handoffPrefix)) return
    this.finishHandoff(src.slice(this.handoffPrefix.length))
  },

  startResume(ticket) {
    if (!loginSecret.test(ticket) || this.resumeTimer || this.received || this.closed) return
    this.resumeDeadline = Date.now() + 5 * 60 * 1000
    const check = async () => {
      if (this.closed || this.received || Date.now() > this.resumeDeadline) return
      const pages = getCurrentPages()
      if (pages[pages.length - 1] !== this) return
      try {
        const result = await resumeSSO(ticket, this.proof)
        if (this.closed || this.received) return
        if (result.confirmed && loginSecret.test(this.proof)) {
          this.finishHandoff(this.proof)
          return
        }
        if (!this.proof && loginSecret.test(result.proof)) {
          this.proof = result.proof
          this.resumeTimer = setTimeout(() => {
            if (this.closed || this.received) return
            this.setData({ src: this.resumeURL + this.proof })
            this.resumeTimer = setTimeout(check, 800)
          }, 1800)
          return
        }
      } catch (error) {
        if ([400, 403, 404].includes(error.status)) return
      }
      if (!this.closed && !this.received) this.resumeTimer = setTimeout(check, 2000)
    }
    this.resumeTimer = setTimeout(check, 2000)
  },

  onUnload() {
    this.closed = true
    clearTimeout(this.resumeTimer)
  },

  finishHandoff(receipt) {
    const pages = getCurrentPages()
    if (pages[pages.length - 1] === this && this.deliverReceipt(receipt)) {
      wx.navigateBack({ delta: 1 })
    }
  },

  receiveResult(event) {
    const messages = event.detail?.data
    if (!Array.isArray(messages)) return
    const message = messages.find((value) => typeof value?.receipt === 'string' && loginSecret.test(value.receipt))
    if (message) this.deliverReceipt(message.receipt)
  },

  deliverReceipt(receipt) {
    if (this.received || !loginSecret.test(receipt)) return false
    this.received = true
    clearTimeout(this.resumeTimer)
    this.getOpenerEventChannel().emit('accountReceipt', receipt)
    return true
  },

  openFailed() {
    this.setData({ error: '无法打开账号登录页，请联系管理员检查小程序业务域名。' })
  }
})
