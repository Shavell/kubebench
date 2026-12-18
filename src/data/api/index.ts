import type { DataProviders } from '../providers'
import type { LiveCapabilities } from '../types'
import {
  createApiAudit,
  createApiInventory,
  createApiPlugins,
  createApiSession,
  createApiUsers,
} from './admin'
import { createApiCluster } from './cluster'
import { createApiCrd } from './crd'
import { createApiMetrics } from './metrics'
import { createApiWorkloadOps } from './workloadOps'
import { createApiUpdates } from './updates'
import { createApiLive } from './watch'
import { createApiIdentity } from './identity'

/**
 * Live providers backed by the Go backend (`/api`). Capabilities come from
 * /api/info for the active cluster; a missing capability makes its
 * provider reject with `capability_unavailable` — never mock data.
 */
export function createApiProviders(capabilities: LiveCapabilities): DataProviders {
  const providers: DataProviders = {
    updateCapabilities(next) {
      if (next.crds !== capabilities.crds) providers.crd = createApiCrd(next.crds)
      if (next.exec !== capabilities.exec) providers.cluster = createApiCluster(next)
      capabilities = next
    },
    cluster: createApiCluster(capabilities),
    crd: createApiCrd(capabilities.crds),
    metrics: createApiMetrics(),
    inventory: createApiInventory(),
    users: createApiUsers(),
    session: createApiSession(),
    audit: createApiAudit(),
    plugins: createApiPlugins(),
    workloadOps: createApiWorkloadOps(),
    updates: createApiUpdates(),
    live: createApiLive(),
    identity: createApiIdentity(),
  }
  return providers
}
