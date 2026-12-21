import { addEventListen, removeEventListen } from './event.js'

const IDLE_MS = 30 * 60 * 1000
const REPORT_INTERVAL = 60 * 1000
// Observe the gestures that scroll a page. A bare scroll event also fires when
// a table refreshes, the router restores a position or a script calls scrollTo.
const gestures = ['pointerdown', 'click', 'keydown', 'input', 'wheel', 'touchstart', 'touchmove']
const options = { capture: true, passive: true }

export function watchConsoleActivity({ sessionId, idleRemainingMs, sessionRemainingMs }, renew, expire) {
  const key = 'gva:activity:' + sessionId
  const start = Date.now()
  const absolute = start + sessionRemainingMs
  let deadline = Math.min(absolute, start + idleRemainingMs)
  let pending = 0
  let nextReport = 0
  let submitting = false
  let stopped = false
  let sharedAt = 0
  let idleTimer, reportTimer

  function stop() {
    stopped = true
    clearTimeout(idleTimer)
    clearTimeout(reportTimer)
    for (const event of gestures) removeEventListen(window, event, record, options)
    removeEventListen(window, 'pointermove', drag, options)
    removeEventListen(window, 'storage', sync)
    removeEventListen(window, 'pageshow', sync)
    removeEventListen(document, 'visibilitychange', visibility)
  }

  function sync() {
    if (stopped) return false
    const now = Date.now()
    // A suspended tab may not have processed storage events or its timer yet.
    try {
      const last = Number(localStorage.getItem(key))
      if (last > 0 && last <= now) extend(last)
    } catch { /* Storage is optional in private browsing. */ }
    if (now >= deadline) {
      stop()
      try { localStorage.removeItem(key) } catch { /* unavailable */ }
      expire()
      return false
    }
    clearTimeout(idleTimer)
    idleTimer = setTimeout(sync, deadline - now)
    return true
  }

  function extend(at) {
    deadline = Math.min(absolute, Math.max(deadline, at + IDLE_MS))
  }

  function schedule() {
    if (!pending || submitting || stopped || reportTimer) return
    reportTimer = setTimeout(report, Math.max(0, nextReport - Date.now()))
  }

  async function report() {
    clearTimeout(reportTimer)
    reportTimer = undefined
    if (!pending || submitting || !sync()) return
    if (Date.now() - pending >= IDLE_MS) {
      pending = 0
      return
    }
    const at = pending
    share(at)
    pending = 0
    submitting = true
    nextReport = Date.now() + REPORT_INTERVAL
    try {
      await renew(at)
    } catch (error) {
      if (stopped) return
      if (error.response?.status === 401 || error.response?.status === 409) {
        stop()
        expire()
        return
      }
      // Retry transient failures with the original event time.
      pending = Math.max(pending, at)
      nextReport = Date.now() + 15000
    } finally {
      submitting = false
      schedule()
    }
  }

  function record(event) {
    if (stopped || !event.isTrusted || document.hidden) return
    const now = Date.now()
    if (now >= deadline && !sync()) return
    extend(now)
    pending = now
    // Keep wheel/touch bursts from synchronously writing on every frame.
    if (now - sharedAt >= 1000) share(now)
    schedule()
  }

  function share(at) {
    sharedAt = at
    try {
      if (Number(localStorage.getItem(key) || 0) < at) localStorage.setItem(key, String(at))
    } catch { /* unavailable */ }
  }

  function drag(event) {
    if (event.buttons) record(event)
  }

  function visibility() {
    if (document.hidden && pending) void report()
    else sync()
  }

  for (const event of gestures) addEventListen(window, event, record, options)
  addEventListen(window, 'pointermove', drag, options)
  addEventListen(window, 'storage', sync)
  addEventListen(window, 'pageshow', sync)
  addEventListen(document, 'visibilitychange', visibility)
  sync()
  return { sessionId, stop, sync }
}
