const { apiOrigin } = require('../config')

const origin = String(apiOrigin || '').replace(/\/$/, '')
let session = null
let pending = null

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

function login() {
  if (session && Date.parse(session.expiresAt) - Date.now() > 15000) return Promise.resolve(session)
  if (pending) return pending
  pending = new Promise((resolve, reject) => {
    wx.login({
      success(value) {
        if (!value.code) reject(new Error('微信登录失败，请重试'))
        else resolve(value.code)
      },
      fail() { reject(new Error('微信登录失败，请重试')) }
    })
  }).then((code) => wxRequest('/login', 'POST', { code }))
    .then((value) => { session = value; return value })
    .finally(() => { pending = null })
  return pending
}

async function call(path, method = 'GET', data) {
  let value = await login()
  try {
    return await wxRequest(path, method, data, value.token)
  } catch (error) {
    if (error.status !== 401) throw error
    session = null
    value = await login()
    return wxRequest(path, method, data, value.token)
  }
}

async function link(code) {
  session = await call('/link', 'POST', { code })
  return session
}

async function unlink() {
  await call('/unlink', 'POST', {})
  session = null
}

module.exports = { call, login, link, unlink }
