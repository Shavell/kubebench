import { useLayoutStore } from '@/core/store/layoutStore'
import type { InventoryProvider } from '@/data/providers'
import { notify } from '@/shared/notify'

/** Whether the page is being reloaded on purpose, so leaving it is not guarded. */
export function unloadAllowed(): boolean {
  return useLayoutStore.getState().leaving
}

/** Reloads the page without the unsaved-changes guard asking (the user already agreed). */
export function reloadPage(): void {
  useLayoutStore.setState({ leaving: true })
  window.location.reload()
}

/**
 * Resolves true at once when no tab has unsaved changes; otherwise asks
 * (TabCloseGuard) whether switching the cluster may discard them. The
 * tabs stay marked dirty either way.
 */
export function confirmDiscardForSwitch(): Promise<boolean> {
  const { tabs, pendingClose } = useLayoutStore.getState()
  const dirty = tabs.filter((t) => t.dirty)
  if (dirty.length === 0) return Promise.resolve(true)
  pendingClose?.cancel?.()
  return new Promise((resolve) =>
    useLayoutStore.setState({
      pendingClose: {
        tabIds: dirty.map((t) => t.id),
        action: 'switchCluster',
        close: () => resolve(true),
        cancel: () => resolve(false),
      },
    }),
  )
}

/**
 * Switches the user's active cluster (by ID) and reloads, as every view and
 * permission depends on it. Unsaved changes are asked about first, and
 * the server is not touched when the user keeps them; `onActivating` runs
 * once the switch goes ahead. A failed switch is a toast and leaves the
 * page (and its unsaved changes) as it was. Resolves whether it switched.
 */
export async function switchCluster(
  inventory: Pick<InventoryProvider, 'activateCluster'>,
  id: number,
  onActivating?: () => void,
): Promise<boolean> {
  if (!(await confirmDiscardForSwitch())) return false
  onActivating?.()
  try {
    await inventory.activateCluster(id)
  } catch (err) {
    notify.error(err)
    return false
  }
  reloadPage()
  return true
}
