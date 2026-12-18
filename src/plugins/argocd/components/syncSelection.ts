interface ResourceId {
  group: string
  kind: string
  namespace: string
  name: string
}

export const resourceKey = (r: ResourceId) => `${r.group}/${r.kind}/${r.namespace}/${r.name}`

/**
 * The resources a selective sync covers: the selected ones that are still
 * in the (refreshed) application. Resources that appeared since are not
 * selected; ones that vanished are dropped. Used for both the "nothing
 * selected" check and the request, so an empty list is never sent.
 */
export function effectiveSelection<T extends ResourceId>(current: readonly T[], selected: ReadonlySet<string>): T[] {
  return current.filter((r) => selected.has(resourceKey(r)))
}
