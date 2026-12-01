// Relative imports with extension: unit-tested with node --test.
import type { AccessCheck, AccessReview, ClusterImpersonation, SessionImpersonation } from '../types.ts'

/**
 * The rules of Kubernetes impersonation in mock mode (design §7.20),
 * free of the mock's state: whom a mock cluster's settings send the mock
 * user as, and what the mock cluster's RBAC lets them do (read only in
 * `kube-system`).
 */
export const MOCK_READ_ONLY_NAMESPACE = 'kube-system'

const READ_VERBS = new Set(['get', 'list', 'watch'])

/** The identity `username` is sent as under `settings`, or null when the cluster does not impersonate. */
export function impersonationFor(settings: ClusterImpersonation | undefined, username: string): SessionImpersonation | null {
  if (!settings?.enabled) return null
  return {
    user: settings.userPrefix + username,
    groups: settings.roleGroup ? ['kubebench:role:admin'] : [],
  }
}

/** Whether the mock cluster's RBAC allows one check for the impersonated user. */
export function mockAllowed(check: AccessCheck): boolean {
  return check.namespace !== MOCK_READ_ONLY_NAMESPACE || READ_VERBS.has(check.verb)
}

/** The answers to `checks` for `identity` (null: the cluster does not impersonate). */
export function reviewFor(identity: SessionImpersonation | null, checks: AccessCheck[]): AccessReview {
  if (!identity) return { enforced: false, results: checks.map(() => ({ allowed: true })) }
  return { enforced: true, user: identity.user, results: checks.map((check) => ({ allowed: mockAllowed(check) })) }
}
