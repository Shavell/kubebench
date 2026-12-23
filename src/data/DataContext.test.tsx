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
