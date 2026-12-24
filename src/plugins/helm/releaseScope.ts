import { ALL_NAMESPACES } from '@/core/store/contextStore'
import type { QueryScope } from '@/data/DataContext'

/**
 * The shortest time between two live refreshes of a release list. Helm
 * keeps releases in Secrets, so the list depends on the `secrets` topic,
 * which changes whenever any Secret does (certificates renewed, tokens
 * rotated); the UI's own Helm actions still refresh at once.
 */
export const RELEASES_LIVE_GAP_MS = 15_000

/** The namespace a release list reads (undefined = all) for the namespace filter. */
export function releaseNamespace(filter: string): string | undefined {
  return filter === ALL_NAMESPACES ? undefined : filter
}

/** What a list of the releases in namespace (undefined = all) reads, for live updates. */
export function releaseListScope(namespace: string | undefined): QueryScope {
  return { topics: ['secrets'], namespace, minGapMs: RELEASES_LIVE_GAP_MS }
}
