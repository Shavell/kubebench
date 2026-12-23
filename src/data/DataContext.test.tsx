import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { deferred, flush, type Deferred } from '@/test/render'
import { ApiError } from './apiClient'
import { QueryActivityContext, refreshData, refreshTopics, useQuery, type QueryScope } from './DataContext'
import { getWatchedTopics } from './invalidation'

/** A query whose answers the test settles one by one. */
function answers<T>() {
  const pending: Deferred<T>[] = []
  const run = vi.fn(() => {
    const answer = deferred<T>()
    pending.push(answer)
    return answer.promise
  })
  return { run, pending, last: () => pending[pending.length - 1] }
}

function renderQuery<T>(run: () => Promise<T>, initial: { deps: unknown[]; scope?: QueryScope }) {
  return renderHook(({ deps, scope }) => useQuery(run, deps, scope), { initialProps: initial })
}

afterEach(() => vi.useRealTimers())

describe('useQuery', () => {
  it('loads, then keeps the data while a refresh reloads it', async () => {
    const q = answers<string>()
    const { result } = renderQuery(q.run, { deps: ['a'] })
    expect(result.current).toMatchObject({ data: null, loading: true, error: null })
    await act(async () => q.last().resolve('one'))
    expect(result.current).toMatchObject({ data: 'one', loading: false })
    act(() => refreshData())
    expect(q.run).toHaveBeenCalledTimes(2)
    expect(result.current).toMatchObject({ data: 'one', loading: true })
    await act(async () => q.last().resolve('two'))
    expect(result.current).toMatchObject({ data: 'two', loading: false })
  })

  it('never shows the data of the previous inputs', async () => {
    const q = answers<string>()
    const { result, rerender } = renderQuery(q.run, { deps: ['a'] })
    await act(async () => q.last().resolve('for a'))
    rerender({ deps: ['b'] })
    expect(result.current).toMatchObject({ data: null, loading: true })
    await act(async () => q.last().resolve('for b'))
    expect(result.current.data).toBe('for b')
  })

  it('does not re-run for equal inputs', async () => {
    const q = answers<string>()
    const { rerender } = renderQuery(q.run, { deps: ['a', 1] })
    rerender({ deps: ['a', 1] })
    expect(q.run).toHaveBeenCalledTimes(1)
  })

  it('ignores the answer of a run that was superseded', async () => {
    const q = answers<string>()
    const { result, rerender } = renderQuery(q.run, { deps: ['a'] })
    const first = q.last()
    rerender({ deps: ['b'] })
    await act(async () => q.last().resolve('for b'))
    await act(async () => first.resolve('for a'))
    expect(result.current.data).toBe('for b')
    await act(async () => first.reject(new Error('late')))
    expect(result.current).toMatchObject({ data: 'for b', error: null })
  })

  it('reports the code and reason of an ApiError', async () => {
    const q = answers<string>()
    const { result } = renderQuery(q.run, { deps: [] })
    await act(async () =>
      q.last().reject(new ApiError(403, 'forbidden', 'denied', { reason: 'kubernetes.forbidden_namespace', params: { namespace: 'shop' } })),
    )
    expect(result.current).toMatchObject({
      data: null,
      loading: false,
      errorCode: 'forbidden',
      errorReason: 'kubernetes.forbidden_namespace',
    })
    expect(result.current.error).toBeTruthy()
  })

  it('reports other failures without a code', async () => {
    const q = answers<string>()
    const { result } = renderQuery(q.run, { deps: [] })
    await act(async () => q.last().reject(new Error('boom')))
    expect(result.current).toMatchObject({ data: null, loading: false, error: 'boom', errorCode: null, errorReason: null })
  })

  it('clears the error when a refresh starts', async () => {
    const q = answers<string>()
    const { result } = renderQuery(q.run, { deps: [] })
    await act(async () => q.last().reject(new ApiError(0, 'network', 'offline')))
    act(() => refreshData())
    expect(result.current).toMatchObject({ loading: true, error: null, errorCode: null })
  })
})

describe('live refreshes of useQuery', () => {
  it('subscribes the topics of its scope while mounted', () => {
    const q = answers<string>()
    const { rerender, unmount } = renderQuery(q.run, { deps: [], scope: { topics: ['pods'] } })
    expect(getWatchedTopics()).toEqual(['pods'])
    rerender({ deps: [], scope: { topics: ['deployments'] } })
    expect(getWatchedTopics()).toEqual(['deployments'])
    unmount()
    expect(getWatchedTopics()).toEqual([])
  })

  it('re-runs for changes in its namespace only', async () => {
    const q = answers<string>()
    const { unmount } = renderQuery(q.run, { deps: [], scope: { topics: ['pods'], namespace: 'shop' } })
    await act(async () => q.last().resolve('x'))
    act(() => refreshTopics([{ topic: 'pods', namespace: 'other' }]))
    act(() => refreshTopics([{ topic: 'services', namespace: 'shop' }]))
    expect(q.run).toHaveBeenCalledTimes(1)
    act(() => refreshTopics([{ topic: 'pods', namespace: 'shop' }]))
    expect(q.run).toHaveBeenCalledTimes(2)
    unmount()
  })

  it('does not overlap a running read: changes meanwhile make one more refresh after it', async () => {
    vi.useFakeTimers()
    const q = answers<string>()
    const { unmount } = renderQuery(q.run, { deps: [], scope: { topics: ['pods'] } })
    act(() => refreshTopics([{ topic: 'pods', namespace: '' }]))
    act(() => refreshTopics([{ topic: 'pods', namespace: '' }]))
    expect(q.run).toHaveBeenCalledTimes(1)
    await act(async () => q.last().resolve('x'))
    await act(async () => vi.advanceTimersByTime(5_000))
    expect(q.run).toHaveBeenCalledTimes(2)
    await act(async () => q.last().resolve('y'))
    await act(async () => vi.advanceTimersByTime(10_000))
    expect(q.run).toHaveBeenCalledTimes(2)
    unmount()
  })

  it('only marks a hidden query stale and refreshes it once it is shown', async () => {
    const q = answers<string>()
    let active = false
    const { rerender, unmount } = renderHook(() => useQuery(q.run, [], { topics: ['pods'] }), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryActivityContext value={active}>{children}</QueryActivityContext>,
    })
    await act(async () => q.last().resolve('x'))
    act(() => refreshTopics([{ topic: 'pods', namespace: '' }]))
    act(() => refreshTopics([{ topic: 'pods', namespace: '' }]))
    expect(q.run).toHaveBeenCalledTimes(1)
    active = true
    rerender()
    await flush()
    expect(q.run).toHaveBeenCalledTimes(2)
    unmount()
  })
})

describe('useQuery keepOnTransientError', () => {
  function renderKeeping<T>(run: () => Promise<T>, deps: unknown[] = ['a']) {
    return renderHook(({ deps }) => useQuery(run, deps, undefined, { keepOnTransientError: true }), { initialProps: { deps } })
  }

  it.each([
    ['a network failure', new ApiError(0, 'network', 'Failed to fetch')],
    ['a server error', new ApiError(503, 'unavailable', 'the cluster connection is being rebuilt')],
    ['a gateway timeout', new ApiError(504, 'http_error', '504 Gateway Timeout')],
    ['a timeout', new DOMException('signal timed out', 'TimeoutError')],
  ])('keeps the loaded data after %s and marks it stale', async (_, err) => {
    vi.useFakeTimers({ now: 1_000_000 })
    const q = answers<string>()
    const { result } = renderKeeping(q.run)
    await act(async () => q.last().resolve('rows'))
    expect(result.current).toMatchObject({ data: 'rows', stale: false, lastSuccessAt: 1_000_000 })
    vi.setSystemTime(1_030_000)
    act(() => refreshData())
    await act(async () => q.last().reject(err))
    expect(result.current).toMatchObject({ data: 'rows', loading: false, stale: true, lastSuccessAt: 1_000_000 })
    expect(result.current.error).toBeTruthy()
    // It stays stale while it tries again, and is fresh after a success.
    act(() => refreshData())
    expect(result.current).toMatchObject({ data: 'rows', loading: true, stale: true })
    expect(result.current.error).toBeTruthy()
    await act(async () => q.last().resolve('new rows'))
    expect(result.current).toMatchObject({ data: 'new rows', stale: false, error: null, lastSuccessAt: 1_030_000 })
  })

  it.each([
    ['401', new ApiError(401, 'session_expired', 'signed out')],
    ['403', new ApiError(403, 'forbidden', 'denied', { reason: 'kubernetes.forbidden_namespace' })],
    ['404', new ApiError(404, 'not_found', 'gone')],
    ['a cluster change', new ApiError(409, 'conflict', 'changed', { reason: 'cluster.changed', params: { cluster: 'b' } })],
    ['a plain error', new Error('boom')],
  ])('drops the data after %s', async (_, err) => {
    const q = answers<string>()
    const { result } = renderKeeping(q.run)
    await act(async () => q.last().resolve('rows'))
    act(() => refreshData())
    await act(async () => q.last().reject(err))
    expect(result.current).toMatchObject({ data: null, stale: false })
    expect(result.current.error).toBeTruthy()
  })

  it('drops the data of the previous inputs, even when stale', async () => {
    const q = answers<string>()
    const { result, rerender } = renderKeeping(q.run)
    await act(async () => q.last().resolve('for a'))
    act(() => refreshData())
    await act(async () => q.last().reject(new ApiError(0, 'network', 'offline')))
    rerender({ deps: ['b'] })
    expect(result.current).toMatchObject({ data: null, loading: true, stale: false, error: null })
    await act(async () => q.last().reject(new ApiError(0, 'network', 'offline')))
    expect(result.current).toMatchObject({ data: null, stale: false })
  })

  it('keeps nothing when nothing was loaded yet', async () => {
    const q = answers<string>()
    const { result } = renderKeeping(q.run)
    await act(async () => q.last().reject(new ApiError(0, 'network', 'offline')))
    expect(result.current).toMatchObject({ data: null, stale: false, lastSuccessAt: null })
    expect(result.current.error).toBeTruthy()
  })

  it('lets no late answer of earlier inputs replace the state', async () => {
    const q = answers<string>()
    const { result, rerender } = renderKeeping(q.run)
    const old = q.last()
    rerender({ deps: ['b'] })
    await act(async () => q.last().resolve('for b'))
    await act(async () => old.reject(new ApiError(503, 'unavailable', 'late')))
    expect(result.current).toMatchObject({ data: 'for b', stale: false, error: null })
  })

  it('drops the data on a failure without the option', async () => {
    const q = answers<string>()
    const { result } = renderQuery(q.run, { deps: [] })
    await act(async () => q.last().resolve('rows'))
    act(() => refreshData())
    await act(async () => q.last().reject(new ApiError(503, 'unavailable', 'down')))
    expect(result.current).toMatchObject({ data: null, stale: false })
  })
})
