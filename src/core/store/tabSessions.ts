import { useMemo, useState } from 'react'
import { create } from 'zustand'
import { useLayoutStore } from './layoutStore'

interface Entry<T extends object = object, K extends string = string> {
  instanceId: symbol
  data?: T
  operation?: { kind: K; id: symbol }
}

// Only layout changes can create entries. A tab id can be reused immediately
// after close, even before the component for the previous opening unmounts.
const useSessions = create<Map<string, Entry>>(() => new Map())

function syncTabs({ tabs }: ReturnType<typeof useLayoutStore.getState>) {
  const current = useSessions.getState()
  const next = new Map<string, Entry>()
  for (const { id } of tabs) next.set(id, current.get(id) ?? { instanceId: Symbol(id) })
  useSessions.setState(next, true)
}

syncTabs(useLayoutStore.getState())
useLayoutStore.subscribe((layout, previous) => {
  if (layout.tabs !== previous.tabs) syncTabs(layout)
})

/** Each tab kind owns its data and operation types. Callbacks capture one opening of the tab. */
export function useTabSession<T extends object, K extends string>(tabId: string, initial: () => T) {
  const entry = useSessions((sessions) => sessions.get(tabId)) as Entry<T, K> | undefined
  const instanceId = entry?.instanceId
  const [fallback, setFallback] = useState(() => ({ instanceId, data: initial() }))
  if (fallback.instanceId !== instanceId) setFallback({ instanceId, data: initial() })

  const actions = useMemo(() => {
    function current(operationId?: symbol) {
      const live = useSessions.getState().get(tabId)
      if (!live || live.instanceId !== instanceId) return
      if (operationId && live.operation?.id !== operationId) return
      return live as Entry<T, K>
    }

    function write(live: Entry<T, K>, patch: Partial<T>, operation?: Entry<T, K>['operation']) {
      const data = { ...(live.data ?? fallback.data), ...patch }
      const next = new Map(useSessions.getState())
      next.set(tabId, { instanceId: live.instanceId, data, operation })
      useSessions.setState(next, true)
    }

    function update(patch: Partial<T>, invalidate?: K) {
      const live = current()
      if (live) write(live, patch, live.operation?.kind === invalidate ? undefined : live.operation)
    }

    function start(kind: K, patch: Partial<T> = {}) {
      const live = current()
      if (!live || live.operation) return
      const id = Symbol(kind)
      write(live, patch, { kind, id })
      return {
        read: () => current(id)?.data,
        finish(result: Partial<T> = {}) {
          const active = current(id)
          if (!active) return false
          write(active, result)
          return true
        },
      }
    }

    return { update, start }
  }, [tabId, instanceId, fallback])

  return {
    session: entry?.data ?? fallback.data,
    busy: entry?.operation?.kind ?? null,
    ...actions,
  }
}
