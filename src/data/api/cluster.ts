import { apiDelete, apiGet, apiGetList, apiPost, type QueryParams } from '../apiClient'
import type { ClusterProvider } from '../providers'
import type { AccessReview, FilteredListOptions, LiveCapabilities } from '../types'
import { apiEditing } from './editing'
import { streamLogs } from './logStream'
import { openTerminal, refusedTerminal } from './terminal'
import { capabilityUnavailable, rejectUnavailable } from './unavailable'

/**
 * GET /api/k8s/<path> (design §4.5). A query string written into `path`
 * (`/api/v1/pods?labelSelector=app%3Dweb`) is merged into `params`, so
 * every parameter is encoded exactly once by qs().
 */
function k8sGet<T>(path: string, params?: QueryParams): Promise<T> {
  const at = path.indexOf('?')
  const bare = at < 0 ? path : path.slice(0, at)
  const inline = at < 0 ? {} : Object.fromEntries(new URLSearchParams(path.slice(at + 1)))
  return apiGet<T>(`/k8s${bare.startsWith('/') ? bare : `/${bare}`}`, { ...inline, ...params })
}

/** The query parameters of FilteredListOptions (design §4.4, "Lists"). */
const filtered = (options?: FilteredListOptions): QueryParams => ({
  limit: options?.limit,
  name: options?.name,
  labelSelector: options?.labelSelector,
})

/** The cluster provider; exec is gated by `capabilities.exec` at the time of each call (the object may change). */
export function createApiCluster(capabilities: LiveCapabilities): ClusterProvider {
  return {
    listNodes: (options) => apiGetList('/nodes', filtered(options)),
    listNamespaces: (options) => apiGetList('/namespaces', { limit: options?.limit }),
    listPods: (ns, options) => apiGetList('/pods', { ns, node: options?.node, ...filtered(options) }),
    listDeployments: (ns, options) => apiGetList('/deployments', { ns, ...filtered(options) }),
    listServices: (ns, options) => apiGetList('/services', { ns, ...filtered(options) }),
    countResource: async (topic, ns) => (await apiGet<{ count: number }>('/count', { topic, ns })).count,
    reviewAccess: async (checks) => {
      const review = await apiPost<AccessReview>('/access/review', { checks })
      return { enforced: review.enforced === true, user: review.user, results: review.results ?? [] }
    },
    getResourceYaml: async (kind, ns, name) =>
      (await apiGet<{ yaml: string }>('/yaml', { kind, ns, name })).yaml,
    // kind keeps objects of different kinds with the same name apart (§4.4).
    listEvents: (kind, ns, name, uid) => apiGet('/events', { kind, ns, name, uid }),
    getPodLogs: (ns, pod, container, options = {}) =>
      apiGet('/logs', {
        ns,
        pod,
        container,
        tail: options.tail,
        previous: options.previous,
        sinceSeconds: options.sinceSeconds,
      }),
    listResource: (key, ns, options) =>
      apiGetList('/resource', { key, ns, limit: options?.limit, type: options?.type }),
    listRecentEvents: (options) =>
      apiGetList('/events/recent', { limit: options.limit, type: options.type, ns: options.namespace }),
    getResource: (key, ns, name) => apiGet('/resource/get', { key, ns, name }),
    execCommand: (ns, pod, container, cmd) =>
      capabilities.exec
        ? apiPost('/exec', undefined, { ns, pod, container, cmd })
        : rejectUnavailable('exec', capabilities.probeIncomplete),
    streamLogs,
    openTerminal: (target, handlers) =>
      capabilities.exec
        ? openTerminal(target, handlers)
        : refusedTerminal(handlers, capabilityUnavailable('exec', capabilities.probeIncomplete).message),
    k8sGet,
    deletePod: async (ns, name) => {
      await apiDelete('/pods', { ns, name })
    },
    restartDeployment: async (ns, name) => {
      await apiPost('/deployments/restart', undefined, { ns, name })
    },
    ...apiEditing,
  }
}
