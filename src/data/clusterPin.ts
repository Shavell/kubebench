// Page lifetime only. A refusal can arrive while boot is loading the plugin
// catalog, before the shell subscribes, so retain it until reload or verified recovery.
let pinned: number | null | undefined
let changedTo: string | null = null
const listeners = new Set<() => void>()

function changed(name: string | null) {
  if (changedTo === name) return
  changedTo = name
  listeners.forEach((listener) => listener())
}

export const clusterPin = {
  observe(cluster: { id: number; name: string } | null): boolean {
    if (pinned === undefined) pinned = cluster?.id ?? null
    if (!cluster || cluster.id === pinned) return true
    changed(cluster.name)
    return false
  },
  id: () => pinned,
  // Before /info there is no pin. Afterwards an empty selection is explicit.
  expected: () => pinned === null ? 'none' : pinned,
  changed: (name: string) => changed(name),
  restored: () => changed(null),
  changedTo: () => changedTo,
  subscribe(listener: () => void) {
    listeners.add(listener)
    return () => listeners.delete(listener)
  },
}
