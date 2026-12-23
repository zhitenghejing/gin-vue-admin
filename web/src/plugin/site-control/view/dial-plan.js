import { inject, ref, watch } from 'vue'
import { lookupPhone } from '../api/site-control.js'

export const libraryRevision = Symbol('phone-library')
export const isMobile = (phone) => /^(?:\+?86|0)?1[3-9]\d{9}$/.test(phone)
export const dialModes = [
  { label: '自动识别', value: 'auto' },
  { label: '强制加 0', value: 'zero' },
  { label: '不加 0', value: 'direct' }
]

// Discard pending previews when switching contacts, changing modes or correcting a prefix.
export function useDialPlan(phone, mode) {
  const plan = ref(null)
  const revision = inject(libraryRevision, ref(0))
  watch([phone, mode, revision], ([number, rule], _, cleanup) => {
    plan.value = null
    if (!/^\+?\d{7,15}$/.test(number)) return
    let current = true
    const timer = setTimeout(async () => {
      try {
        const result = await lookupPhone(number, rule || 'auto')
        if (current && result.code === 0) plan.value = result.data
      } catch {
        // The request handler reports the failure. Never confirm a stale destination.
      }
    }, 200)
    cleanup(() => {
      clearTimeout(timer)
      current = false
    })
  }, { immediate: true, flush: 'sync' })
  return plan
}
