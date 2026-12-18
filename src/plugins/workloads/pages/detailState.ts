/** What a detail page shows for an object it looks up in a list query. */
export type DetailState = 'loading' | 'failed' | 'gone' | 'found'

/** Decides from the list query and whether the object is in it; gone only after a successful load. */
export function detailState(
  query: { data: unknown; loading: boolean; error: string | null },
  found: boolean,
): DetailState {
  if (found) return 'found'
  if (query.error) return 'failed'
  if (query.loading || !query.data) return 'loading'
  return 'gone'
}
