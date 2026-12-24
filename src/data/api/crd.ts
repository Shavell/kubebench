import { apiGet, apiGetList } from '../apiClient'
import type { CrdProvider } from '../providers'
import type { LiveCapabilities } from '../types'
import { rejectUnavailable } from './unavailable'

/** CRD listing, gated by `capabilities.crds` at the time of each call (the object may change). */
export function createApiCrd(capabilities: Pick<LiveCapabilities, 'crds' | 'probeIncomplete'>): CrdProvider {
  return {
    listCrds: () => (capabilities.crds ? apiGet('/crds') : rejectUnavailable('crds', capabilities.probeIncomplete)),
    getCrd: (name) =>
      capabilities.crds ? apiGet(`/crds/${encodeURIComponent(name)}`) : rejectUnavailable('crds', capabilities.probeIncomplete),
    listCustomResources: (crd, options) =>
      capabilities.crds ? apiGetList('/crds/instances', { crd, limit: options?.limit }) : rejectUnavailable('crds', capabilities.probeIncomplete),
  }
}
