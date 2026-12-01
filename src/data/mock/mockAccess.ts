import type { AccessCheck, AccessReview, ClusterEntry, SessionImpersonation } from '../types'
import { activeMockCluster } from './mockInventory'
import { MOCK_USERNAME } from './mockUsers'

/**
 * Kubernetes impersonation in mock mode (design §7.17). With the active
 * mock cluster's impersonation on, the mock admin is sent as
 * `<userPrefix>admin` and the cluster's RBAC lets them only read in
 * `kube-system`, so the UI shows what the cluster would refuse.
 */
export const MOCK_READ_ONLY_NAMESPACE = 'kube-system'

const READ_VERBS = new Set(['get', 'list', 'watch'])

/** The impersonated identity of the mock session, or null when the cluster does not impersonate. */
export function mockImpersonation(cluster: ClusterEntry = activeMockCluster()): SessionImpersonation | null {
  const settings = cluster.impersonation
  if (!settings?.enabled) return null
  return {
    user: settings.userPrefix + MOCK_USERNAME,
    groups: settings.roleGroup ? ['kubebench:role:admin'] : [],
  }
}

/** Whether the mock cluster's RBAC allows one check for the impersonated user. */
export function mockAllowed(check: AccessCheck): boolean {
  return check.namespace !== MOCK_READ_ONLY_NAMESPACE || READ_VERBS.has(check.verb)
}

export function mockReviewAccess(checks: AccessCheck[]): AccessReview {
  const identity = mockImpersonation()
  if (!identity) return { enforced: false, results: checks.map(() => ({ allowed: true })) }
  return { enforced: true, user: identity.user, results: checks.map((check) => ({ allowed: mockAllowed(check) })) }
}
