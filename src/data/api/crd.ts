import { apiGet, apiGetList } from '../apiClient'
import type { CrdProvider } from '../providers'
import type { LiveCapabilities } from '../types'
import { rejectUnavailable } from './unavailable'

/** CRD listing, gated by `capabilities.crds` at the time of each call (the object may change). */
export function createApiCrd(capabilities: Pick<LiveCapabilities, 'crds'>): CrdProvider {
  return {
    listCrds: () => (capabilities.crds ? apiGet('/crds') : rejectUnavailable('crds')),
    listCustomResources: (crd, options) =>
      capabilities.crds ? apiGetList('/crds/instances', { crd, limit: options?.limit }) : rejectUnavailable('crds'),
  }
}
