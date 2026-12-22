// Relative imports with extension: unit-tested with node --test.
import { impersonationPrefixProblem } from '../../data/rules.ts'
import type { ClusterImpersonation } from '../../data/types.ts'

/** The impersonation settings form (design §7.20): validation and the PATCH body. */
export type PrefixField = 'userPrefix' | 'externalUserPrefix' | 'groupPrefix'
const PREFIX_FIELDS: readonly PrefixField[] = ['userPrefix', 'externalUserPrefix', 'groupPrefix']

/** The prefix fields the server would refuse (kube.ValidatePrefix), with the problem's i18n key. */
export function prefixProblems(settings: ClusterImpersonation): Partial<Record<PrefixField, string>> {
  const out: Partial<Record<PrefixField, string>> = {}
  for (const field of PREFIX_FIELDS) {
    const problem = impersonationPrefixProblem(settings[field], field === 'groupPrefix')
    if (problem) out[field] = `impersonation.errors.${problem}`
  }
  return out
}

/** The settings fields that differ from `stored`, for a PATCH. */
export function changedImpersonation(
  stored: ClusterImpersonation,
  next: ClusterImpersonation,
): Partial<ClusterImpersonation> | undefined {
  const changed: Partial<ClusterImpersonation> = {}
  for (const key of Object.keys(next) as (keyof ClusterImpersonation)[]) {
    if (next[key] !== stored[key]) Object.assign(changed, { [key]: next[key] })
  }
  return Object.keys(changed).length > 0 ? changed : undefined
}
