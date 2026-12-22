// Relative imports with extension: unit-tested with node --test.
import type { CloudCredentials, ClusterImpersonation } from '../../data/types.ts'
import { prefixProblems, type PrefixField } from './impersonation.ts'

/**
 * The Add cluster form's payload (design §7.20): a kubeconfig-backed cluster
 * can carry impersonation settings from the start; bookmarks never do.
 */
export type AddClusterSource = 'content' | 'path' | 'address'

export interface AddClusterDraft {
  name: string
  source: AddClusterSource
  content?: string
  path?: string
  address?: string
  context?: string
  credentials?: CloudCredentials | null
  impersonation: ClusterImpersonation
}

export interface AddClusterRequest {
  name: string
  content?: string
  kubeconfigPath?: string
  address?: string
  context?: string
  credentials?: CloudCredentials
  impersonation?: ClusterImpersonation
}

/** The impersonation part of an Add request: omitted for bookmarks and while off. */
export function addClusterImpersonation(
  source: AddClusterSource,
  settings: ClusterImpersonation,
): ClusterImpersonation | undefined {
  if (source === 'address' || !settings.enabled) return undefined
  return { ...settings }
}

/** The prefix fields the server would refuse, when the source keeps a connection and impersonation is on. */
export function addClusterImpersonationProblems(
  source: AddClusterSource,
  settings: ClusterImpersonation,
): Partial<Record<PrefixField, string>> {
  if (source === 'address' || !settings.enabled) return {}
  return prefixProblems(settings)
}

/** The single POST /api/clusters body for the current form state. */
export function addClusterPayload(draft: AddClusterDraft): AddClusterRequest {
  const payload: AddClusterRequest = { name: draft.name.trim() }
  if (draft.source === 'content') payload.content = draft.content ?? ''
  if (draft.source === 'path') payload.kubeconfigPath = (draft.path ?? '').trim()
  if (draft.source === 'address') payload.address = (draft.address ?? '').trim()
  if (draft.source !== 'address') {
    const context = (draft.context ?? '').trim()
    if (context) payload.context = context
    const credentials = draft.credentials ?? undefined
    if (credentials) payload.credentials = credentials
    const impersonation = addClusterImpersonation(draft.source, draft.impersonation)
    if (impersonation) payload.impersonation = impersonation
  }
  return payload
}
