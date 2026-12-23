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
 * /api/info for the active cluster (updateCapabilities takes newer ones);
 * a missing capability makes its provider reject with
 * `capability_unavailable` — never mock data.
 */
export function createApiProviders(initial: LiveCapabilities): DataProviders {
  // One object the gated providers read at call time: an update reaches the
  // providers components already took from the context.
  const capabilities: LiveCapabilities = { ...initial }
  const providers: DataProviders = {
    updateCapabilities(next) {
      Object.assign(capabilities, next)
    },
    cluster: createApiCluster(capabilities),
    crd: createApiCrd(capabilities),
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
