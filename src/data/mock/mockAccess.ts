import type { AccessCheck, AccessReview, ClusterEntry, SessionImpersonation } from '../types'
import { impersonationFor, reviewFor } from './mockAccessRules'
import { activeMockCluster } from './mockInventory'
import { MOCK_USERNAME } from './mockUsers'

/**
 * Kubernetes impersonation in mock mode (design §7.20). With the active
 * mock cluster's impersonation on, the mock admin is sent as
 * `<userPrefix>admin` and the cluster's RBAC lets them only read in
 * `kube-system`, so the UI shows what the cluster would refuse (the rules:
 * mockAccessRules.ts).
 */
export { MOCK_READ_ONLY_NAMESPACE, mockAllowed } from './mockAccessRules'

/** The impersonated identity of the mock session, or null when the cluster does not impersonate. */
export function mockImpersonation(cluster: ClusterEntry = activeMockCluster()): SessionImpersonation | null {
  return impersonationFor(cluster.impersonation, MOCK_USERNAME)
}

export function mockReviewAccess(checks: AccessCheck[]): AccessReview {
  return reviewFor(mockImpersonation(), checks)
}
