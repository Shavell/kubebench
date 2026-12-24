import { createContext, useContext, useEffect, useRef, useState, type DependencyList } from 'react'
import { errorMessage, isApiError } from './apiClient'
import type { DataProviders } from './providers'
import * as invalidation from './invalidation'
import type { QueryHandle, QueryScope } from './invalidation'
import type { WatchChange } from './types'

export type { QueryScope } from './invalidation'

/** Re-runs every mounted query, e.g. after a change the UI made. */
export function refreshData(): void {
  invalidation.refreshData()
}

/** Re-runs the queries that read the changed topics (see ./invalidation). */
export function refreshTopics(changes: readonly WatchChange[]): void {
  invalidation.refreshTopics(changes)
}

export const DataContext = createContext<DataProviders | null>(null)

/**
 * Whether the queries below can be seen: a container that keeps hidden
 * pages mounted (the side editor group, the editors behind a maximized
 * panel) provides false for them, so live updates mark them stale instead
 * of re-reading (see ./invalidation). Default: shown.
 */
export const QueryActivityContext = createContext(true)

export function useProviders(): DataProviders {
  const providers = useContext(DataContext)
  if (!providers) throw new Error('DataContext.Provider is missing')
  return providers
}

export interface QueryState<T> {
  data: T | null
  loading: boolean
  /** Message of the last failure; null when the last run succeeded. */
  error: string | null
  /** ApiError code of the last failure (e.g. `capability_unavailable`), when known. */
  errorCode: string | null
  /** Reason code of the last failure (e.g. `kubernetes.forbidden_namespace`), when the server gave one. */
  errorReason: string | null
  /**
   * `data` is from an earlier read: the last refresh failed transiently
   * (`error` says why) and the query keeps its data (`keepOnTransientError`).
   */
  stale: boolean
  /** When `data` was read (Date.now()); null before the first success. */
  lastSuccessAt: number | null
}

export interface QueryOptions {
  /**
   * Keep the loaded data when a refresh of the same inputs fails
   * transiently (network, timeout, 5xx): the state then carries both the
   * data, marked `stale`, and the `error`. Other failures (401, 403, 404, a
   * cluster change, …) and new inputs still drop it. For views that render
   * `data` first and `error` as a notice above it.
   */
  keepOnTransientError?: boolean
}

const LOADING: QueryState<never> = {
  data: null,
  loading: true,
  error: null,
  errorCode: null,
  errorReason: null,
  stale: false,
  lastSuccessAt: null,
}

/** A failure that a later refresh may not repeat: the server or the network, not the request. */
export function isTransientError(err: unknown): boolean {
  if (isApiError(err)) return err.status === 0 || err.status >= 500
  return err instanceof DOMException && err.name === 'TimeoutError'
}

function sameDeps(a: DependencyList, b: DependencyList): boolean {
  return a.length === b.length && a.every((value, i) => Object.is(value, b[i]))
}

/**
 * Registers the query with the invalidation bus (see ./invalidation) and
 * re-renders with a new version whenever the bus refreshes it. The handle
 * reports the query's reads, which paces live refreshes.
 */
function useRefreshVersion(scope: QueryScope | undefined): { version: number; handle: { current: QueryHandle | null } } {
  const [version, setVersion] = useState(0)
  const handle = useRef<QueryHandle | null>(null)
  const active = useContext(QueryActivityContext)
  const topics = scope?.topics?.join(',') ?? ''
  const namespace = scope?.namespace
  const minGapMs = scope?.minGapMs
  useEffect(() => {
    const refresh = () => setVersion((v) => v + 1)
    const registered = invalidation.registerQuery(
      { topics: topics ? topics.split(',') : undefined, namespace, minGapMs },
      refresh,
    )
    handle.current = registered
    return () => {
      registered.unregister()
      if (handle.current === registered) handle.current = null
    }
  }, [topics, namespace, minGapMs])
  useEffect(() => {
    handle.current?.setActive(active)
  }, [active, topics, namespace, minGapMs])
  return { version, handle }
}

/**
 * Runs an async query, re-running it when `deps` change or when
 * refreshData() is called. `scope` names the resources the query reads
 * (topics like `pods`, optionally one namespace), so that live updates
 * (refreshTopics) re-run only the queries a change concerns; queries
 * without topics re-run on refreshData() and auto-refresh only. A refresh
 * keeps the previous data while reloading; new `deps` never show the data
 * of the old ones (a page reused for another resource must not render the
 * old rows with its new columns). With `keepOnTransientError` a failed
 * refresh keeps the data (see QueryOptions).
 */
export function useQuery<T>(
  query: () => Promise<T>,
  deps: DependencyList,
  scope?: QueryScope,
  options?: QueryOptions,
): QueryState<T> {
  const { version, handle } = useRefreshVersion(scope)
  const keepOnTransientError = options?.keepOnTransientError === true
  // `deps` names the inputs the state was loaded for.
  const [state, setState] = useState<{ deps: DependencyList; value: QueryState<T> }>({ deps, value: LOADING })

  useEffect(() => {
    let cancelled = false
    // Marking the query as loading when it starts is the point of this
    // effect; it is one update per run, not a cascade.
    // oxlint-disable-next-line react/set-state-in-effect
    setState((s) => {
      if (!sameDeps(s.deps, deps)) return { deps, value: LOADING }
      // Stale data keeps its error until a refresh succeeds.
      const cleared = s.value.stale ? {} : { error: null, errorCode: null, errorReason: null }
      return { deps, value: { ...s.value, ...cleared, loading: true } }
    })
    const reads = handle.current
    reads?.begin()
    query()
      .then((data) => {
        if (cancelled) return
        reads?.end()
        setState({
          deps,
          value: { data, loading: false, error: null, errorCode: null, errorReason: null, stale: false, lastSuccessAt: Date.now() },
        })
      })
      .catch((err: unknown) => {
        if (cancelled) return
        reads?.end()
        const failure = {
          loading: false,
          error: errorMessage(err),
          errorCode: isApiError(err) ? err.code : null,
          errorReason: (isApiError(err) && err.reason) || null,
        }
        // Compared with the state as it is now, so nothing older can win.
        setState((s) => {
          const keep = keepOnTransientError && sameDeps(s.deps, deps) && s.value.data !== null && isTransientError(err)
          return {
            deps,
            value: keep
              ? { ...s.value, ...failure, stale: true }
              : { ...failure, data: null, stale: false, lastSuccessAt: null },
          }
        })
      })
    return () => {
      cancelled = true
    }
    // `query` is a fresh closure every render; callers list its inputs in `deps`.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, version])

  return sameDeps(state.deps, deps) ? state.value : LOADING
}

/** useQuery over the core data providers, so plugin UIs never touch fetch mechanics. */
export function useProviderQuery<T>(
  query: (providers: DataProviders) => Promise<T>,
  deps: DependencyList,
  scope?: QueryScope,
  options?: QueryOptions,
): QueryState<T> {
  const providers = useProviders()
  return useQuery(() => query(providers), [providers, ...deps], scope, options)
}
