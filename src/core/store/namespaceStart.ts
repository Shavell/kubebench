import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import { dataMode, type DataMode } from '@/data/mode'
import { useContextStore } from './contextStore'
import { startNamespace } from './namespaceOrder'
import {
  adoptLegacyScope,
  migrateScopedStore,
  namespaceScope,
  SCOPED_STORE_VERSION,
  useNamespacePrefsStore,
  type ScopedStore,
} from './namespacePrefsStore'

/**
 * The namespace filter a session starts with (design §7.16): the one the
 * user last chose on the cluster, else the cluster's default namespace
 * (the kubeconfig context's, or one the credential may use when it cannot
 * list namespaces), else all namespaces. The last choice is kept in this
 * browser per user and cluster.
 */
interface LastNamespaceState extends ScopedStore<string> {
  remember: (scope: string, namespace: string) => void
}

export const useLastNamespaceStore = create<LastNamespaceState>()(
  persist(
    (set) => ({
      byScope: {},
      legacy: {},
      remember: (scope, namespace) => set((s) => ({ byScope: { ...s.byScope, [scope]: namespace } })),
    }),
    { name: 'kubebench.lastNamespace', version: SCOPED_STORE_VERSION, migrate: migrateScopedStore<string> },
  ),
)


let unsubscribe: (() => void) | null = null

/**
 * Sets the namespace filter for the booted session and remembers later
 * choices. Boot calls it once `dataMode` is set.
 */
export function initNamespace(mode: DataMode = dataMode): void {
  // Preferences stored by cluster name (before 1.0) move to the cluster's ID once.
  const prefs = adoptLegacyScope(useNamespacePrefsStore.getState(), mode)
  if (prefs) useNamespacePrefsStore.setState(prefs)
  const last = adoptLegacyScope(useLastNamespaceStore.getState(), mode)
  if (last) useLastNamespaceStore.setState(last)
  const remembered = useLastNamespaceStore.getState().byScope[namespaceScope(mode)]
  useContextStore.getState().setNamespace(startNamespace(mode.capabilities?.defaultNamespace, remembered))
  unsubscribe?.()
  // The scope is taken at each change (boot passes the live dataMode, which a session re-read updates).
  unsubscribe = useContextStore.subscribe((state, previous) => {
    if (state.namespace !== previous.namespace) useLastNamespaceStore.getState().remember(namespaceScope(mode), state.namespace)
  })
}
