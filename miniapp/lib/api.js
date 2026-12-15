const { apiOrigin } = require('../config')

const origin = String(apiOrigin || '').replace(/\/$/, '')
let session = null
let pendingWechat = null

function wxRequest(path, method, data, token) {
  if (!/^https:\/\/[^/]+$/.test(origin)) return Promise.reject(new Error('请配置已审核的 HTTPS 服务地址'))
  return new Promise((resolve, reject) => {
    wx.request({
      url: origin + '/api/site-wechat/mini' + path,
      method, data, timeout: 12000,
      header: token ? { Authorization: 'Bearer ' + token } : {},
      success({ statusCode, data: value }) {
        if (statusCode === 200 && value && value.code === 0) {
          resolve(value.data)
        } else {
          const error = new Error(value?.msg || '请求未完成，请稍后重试')
          error.status = statusCode
          reject(error)
        }
      },
      fail() { reject(new Error('网络暂不可用')) }
    })
  })
}

function wxCode() {
  return new Promise((resolve, reject) => {
    wx.login({
      success(value) {
        if (value.code) resolve(value.code)
        else reject(new Error('微信登录失败，请重试'))
      },
      fail() { reject(new Error('微信登录失败，请重试')) }
    })
  })
}

function login() {
  if (!pendingWechat) {
    pendingWechat = wxCode().then((code) => wxRequest('/login', 'POST', { code }))
      .then((value) => {
        session = value.authenticated ? value : null
        return value
      })
      .finally(() => { pendingWechat = null })
  }
  return pendingWechat
}

function resume() {
  return session ? Promise.resolve(session) : login()
}

async function startSSO() {
  const value = await wxRequest('/sso/start', 'POST')
  if (!value?.ticket || !value.loginUrl?.startsWith(origin + '/api/site-wechat/bind?')) {
    throw new Error('账号登录入口暂不可用')
  }
  return value
}

function resumeSSO(ticket, proof) {
  return wxRequest('/sso/resume', 'POST', { ticket, proof })
}

async function exchangeSSO(ticket, receipt) {
  const value = await wxRequest('/sso/exchange', 'POST', { ticket, code: receipt })
  if (!value?.authenticated || !value.token) throw new Error('账号登录未完成')
  session = value
  return session
}

async function call(path, method = 'GET', data) {
  if (!session?.token) throw new Error('请先登录')
  const current = session
  try {
    return await wxRequest(path, method, data, current.token)
  } catch (error) {
    if (error.status === 401 && session === current) session = null
    throw error
  }
}

async function link() {
  const value = await call('/link', 'POST', { code: await wxCode() })
  session = { ...session, wechatBound: value.wechatBound }
  return session
}

async function unlink() {
  const value = await call('/unlink', 'POST', {})
  session = { ...session, wechatBound: value.wechatBound }
  return session
}

async function logout() {
  if (session) await call('/logout', 'POST', {})
  session = null
}

module.exports = { call, login, resume, startSSO, resumeSSO, exchangeSSO, link, unlink, logout }
