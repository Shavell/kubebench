import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import { dataMode, useDataMode, type DataMode } from '@/data/mode'
import { EMPTY_PREFS, orderNamespaces, toggled, type NamespacePrefs, type OrderedNamespaces } from './namespaceOrder'

/**
 * Favourite (pinned) and hidden namespaces, persisted in this browser per
 * user and cluster: a namespace pinned on one cluster says nothing about
 * another cluster's namespace of the same name.
 */
interface NamespacePrefsState extends ScopedStore<NamespacePrefs> {
  togglePinned: (scope: string, namespace: string) => void
  toggleHidden: (scope: string, namespace: string) => void
}

/**
 * Per-scope values persisted in this browser. `legacy` holds what was
 * stored before scopes named the cluster by ID (by name), until the
 * cluster of that name is next active (adoptLegacyScope).
 */
export interface ScopedStore<T> {
  byScope: Record<string, T>
  legacy: Record<string, T>
}

/** Persist version of the scoped stores: 1 = scopes name the cluster by ID. */
export const SCOPED_STORE_VERSION = 1

/** Puts the values a store kept before scopes named the cluster by ID (version 0) aside in `legacy`. */
export function migrateScopedStore<T>(persisted: unknown, version: number): ScopedStore<T> {
  const state = (persisted ?? {}) as Partial<ScopedStore<T>>
  if (version < 1) return { byScope: {}, legacy: state.byScope ?? {} }
  return { byScope: state.byScope ?? {}, legacy: state.legacy ?? {} }
}

/**
 * Moves the value kept under the session's former scope (by cluster name)
 * to its scope by cluster ID, unless that has one already; either way the
 * former entry is dropped, so a cluster that takes the name later starts
 * afresh. Returns the store's changed part, or null when there is nothing
 * to move.
 */
export function adoptLegacyScope<T>(state: ScopedStore<T>, mode: DataMode): Pick<ScopedStore<T>, 'byScope' | 'legacy'> | null {
  const former = legacyNamespaceScope(mode)
  if (!(former in state.legacy)) return null
  const scope = namespaceScope(mode)
  const { [former]: value, ...legacy } = state.legacy
  return { legacy, byScope: scope in state.byScope ? state.byScope : { ...state.byScope, [scope]: value } }
}

export const useNamespacePrefsStore = create<NamespacePrefsState>()(
  persist(
    (set) => ({
      byScope: {},
      legacy: {},
      // Pinned and hidden exclude each other: pinning shows, hiding unpins.
      togglePinned: (scope, namespace) =>
        set((s) => {
          const prefs = s.byScope[scope] ?? EMPTY_PREFS
          const pinned = toggled(prefs.pinned, namespace)
          const hidden = prefs.hidden.filter((n) => n !== namespace)
          return { byScope: { ...s.byScope, [scope]: { pinned, hidden } } }
        }),
      toggleHidden: (scope, namespace) =>
        set((s) => {
          const prefs = s.byScope[scope] ?? EMPTY_PREFS
          const hidden = toggled(prefs.hidden, namespace)
          const pinned = prefs.pinned.filter((n) => n !== namespace)
          return { byScope: { ...s.byScope, [scope]: { pinned, hidden } } }
        }),
    }),
    { name: 'kubebench.namespaces', version: SCOPED_STORE_VERSION, migrate: migrateScopedStore<NamespacePrefs> },
  ),
)

/**
 * The preference scope of a session: data mode, user and active cluster,
 * by its ID (IDs are never reused), so a rename keeps the preferences and
 * a new cluster of an old name does not inherit them.
 */
export function namespaceScope(mode: DataMode = dataMode): string {
  return `${mode.mode}:${mode.user ?? ''}@${mode.cluster ? `id:${mode.cluster.id}` : mode.context}`
}

/** The scope as it was before it named the cluster by ID. */
function legacyNamespaceScope(mode: DataMode): string {
  return `${mode.mode}:${mode.user ?? ''}@${mode.cluster?.name ?? mode.context}`
}

/** The active cluster's namespace preferences, with toggles bound to it. */
export function useNamespacePrefs(): NamespacePrefs & {
  scope: string
  togglePinned: (namespace: string) => void
  toggleHidden: (namespace: string) => void
} {
  const scope = namespaceScope(useDataMode())
  const prefs = useNamespacePrefsStore((s) => s.byScope[scope]) ?? EMPTY_PREFS
  const togglePinned = useNamespacePrefsStore((s) => s.togglePinned)
  const toggleHidden = useNamespacePrefsStore((s) => s.toggleHidden)
  return {
    ...prefs,
    scope,
    togglePinned: (namespace) => togglePinned(scope, namespace),
    toggleHidden: (namespace) => toggleHidden(scope, namespace),
  }
}

/**
 * Namespaces for a picker of the active cluster, favourites first and
 * hidden ones left out (`selected` always stays, so a filter in use does
 * not vanish from its own select).
 */
export function useNamespaceChoices(names: readonly string[], selected?: string): OrderedNamespaces {
  const prefs = useNamespacePrefs()
  return orderNamespaces(names, prefs, { keep: selected })
}
