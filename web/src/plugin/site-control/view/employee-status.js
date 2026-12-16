import { ref, watch } from 'vue'

// Each lookup contacts the identity provider. Only query the visible roster,
// and discard responses from a previous customer or list refresh.
export function useEmployeeStatus(ids, fetchStatus) {
  const statuses = ref({})
  let controller

  async function refresh(id) {
    if (!controller || controller.signal.aborted || statuses.value[id]?.loading) return
    const { signal } = controller
    statuses.value[id] = { loading: true }
    try {
      const result = await fetchStatus(id, signal)
      if (signal.aborted) return
      statuses.value[id] = result.code === 0 && result.data ? result.data : { failed: true }
    } catch {
      if (!signal.aborted) statuses.value[id] = { failed: true }
    }
  }

  watch(ids, (visible, _, onCleanup) => {
    const batch = new AbortController()
    controller = batch
    onCleanup(() => batch.abort())
    statuses.value = {}
    let cursor = 0
    async function worker() {
      while (!batch.signal.aborted && cursor < visible.length) {
        const id = visible[cursor++]
        if (!statuses.value[id]) await refresh(id)
      }
    }
    for (let i = 0; i < Math.min(4, visible.length); i++) void worker()
  }, { immediate: true })

  return { statuses, refresh }
}
