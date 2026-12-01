import type { ConditionStatus, ParentRef, RouteBackend, RouteMatch } from '../data/types.ts'

/**
 * Display helpers for Gateway API values that are not UI strings: object
 * references, matches and backends read the way they are written in YAML.
 */

export const GATEWAY_GROUP = 'gateway.networking.k8s.io'

/** The live-update topic of a Gateway API resource (design §7.10). */
export const topicOf = (resource: string): string => `${resource}.${GATEWAY_GROUP}`

/** "ns/name" of a parent, with ":section" or ":port"; a parent that is not a Gateway is prefixed with its kind. */
export function parentText(p: ParentRef): string {
  const kind = p.group === GATEWAY_GROUP && p.kind === 'Gateway' ? '' : `${p.kind} `
  const section = p.sectionName ? `:${p.sectionName}` : p.port ? `:${p.port}` : ''
  return `${kind}${p.namespace}/${p.name}${section}`
}

/** "ns/name:port" of a Service backend, "Kind ns/name:port" of any other. */
export function backendText(b: RouteBackend): string {
  const kind = b.service ? '' : `${b.kind} `
  return `${kind}${b.namespace}/${b.name}${b.port ? `:${b.port}` : ''}`
}

/** One match as one line: path, method, headers and query parameters. */
export function matchText(m: RouteMatch): string {
  const parts = [m.path, m.method, ...(m.headers ?? []).map((h) => `header ${h}`), ...(m.queryParams ?? []).map((q) => `query ${q}`)]
  return parts.filter(Boolean).join(' · ')
}

/** Whether a parent reference names the Gateway namespace/name. */
export function namesGateway(p: ParentRef, namespace: string, name: string): boolean {
  return p.group === GATEWAY_GROUP && p.kind === 'Gateway' && p.namespace === namespace && p.name === name
}

/** Badge tone of a condition status: True is good, False bad, anything else pending. */
export function statusTone(status: ConditionStatus): 'success' | 'error' | 'warning' | 'neutral' {
  switch (status) {
    case 'True':
      return 'success'
    case 'False':
      return 'error'
    case 'Unknown':
      return 'warning'
  }
  return 'neutral'
}

/** "group/Kind" of a ReferenceGrant side, "Kind" for the core group. */
export function groupKind(group: string, kind: string): string {
  return group ? `${group}/${kind}` : kind
}
