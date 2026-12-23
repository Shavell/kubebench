import { act, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { useSettingsStore } from '@/core/store/settingsStore'
import { ApiError } from '@/data/apiClient'
import type { WatchHandlers } from '@/data/streams'
import { DataContext } from '@/data/DataContext'
import { clusterPin } from '@/data/clusterPin'
import { registerQuery } from '@/data/invalidation'
import { fakeProviders } from '@/test/render'
import { LiveUpdates } from './LiveUpdates'
import { useLiveStore } from './liveStore'

// The cluster pin is a module singleton: a test that switches clusters must not leak into the next one.
afterEach(() => clusterPin.restored())

it('stops automatic refreshes when the cluster changes', () => {
  vi.useFakeTimers()
  const refresh = vi.fn()
  const query = registerQuery({ topics: ['pods'] }, refresh)
  try {
    useSettingsStore.setState({ liveUpdates: true, autoRefreshSeconds: 0 })
    const close = vi.fn()
    const watch = vi.fn((_topics: readonly string[], _handlers: WatchHandlers) => ({ close }))
    render(<DataContext value={{ ...fakeProviders(), live: { watch } }}><LiveUpdates /></DataContext>)
    act(() => watch.mock.calls[0][1].onFailure(new ApiError(403, 'forbidden', 'denied')))
    act(() => vi.advanceTimersByTime(30000))
    expect(refresh).toHaveBeenCalledOnce()
    act(() => clusterPin.changed('other'))
    expect.soft(vi.getTimerCount()).toBe(0)
    act(() => vi.advanceTimersByTime(60000))
    expect(refresh).toHaveBeenCalledOnce()
  } finally {
    query.unregister()
    vi.useRealTimers()
  }
})

it('refreshes polled topics on a timer, whatever characters they hold', () => {
  vi.useFakeTimers()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  const pods = vi.fn()
  const odd = vi.fn()
  const queries = [registerQuery({ topics: ['pods'] }, pods), registerQuery({ topics: ['a,b'] }, odd)]
  try {
    useSettingsStore.setState({ liveUpdates: true, autoRefreshSeconds: 0 })
    const watch = vi.fn((_topics: readonly string[], _handlers: WatchHandlers) => ({ close: vi.fn() }))
    render(<DataContext value={{ ...fakeProviders(), live: { watch } }}><LiveUpdates /></DataContext>)
    expect(watch.mock.calls[0][0]).toEqual(['pods'])
    act(() => watch.mock.calls[0][1].onStatus({ topic: 'pods', mode: 'live' }))
    // Live pods refresh once when the stream reports them live, never on the timer.
    expect(pods).toHaveBeenCalledOnce()
    act(() => vi.advanceTimersByTime(30000))
    expect(odd).toHaveBeenCalledOnce()
    expect(pods).toHaveBeenCalledOnce()
  } finally {
    queries.forEach((q) => q.unregister())
    vi.useRealTimers()
  }
})

it('refreshes the views a refused replacement stream would have covered on a timer', () => {
  vi.useFakeTimers()
  const pods = vi.fn()
  const pvcs = vi.fn()
  const queries = [registerQuery({ topics: ['pods'] }, pods)]
  try {
    useSettingsStore.setState({ liveUpdates: true, autoRefreshSeconds: 0 })
    const watch = vi.fn((_topics: readonly string[], _handlers: WatchHandlers) => ({ close: vi.fn() }))
    render(<DataContext value={{ ...fakeProviders(), live: { watch } }}><LiveUpdates /></DataContext>)
    act(() => watch.mock.calls[0][1].onStatus({ topic: 'pods', mode: 'live' }))
    queries.push(registerQuery({ topics: ['persistentvolumeclaims'] }, pvcs))
    act(() => vi.advanceTimersByTime(250))
    act(() => watch.mock.calls[1][1].onFailure(new ApiError(429, 'rate_limited', 'too many streams')))
    expect(useLiveStore.getState().state).toBe('degraded')
    act(() => vi.advanceTimersByTime(30000))
    expect(pvcs).toHaveBeenCalledOnce()
    expect(pods).toHaveBeenCalledOnce() // when the stream reported it live, not on the timer
  } finally {
    queries.forEach((q) => q.unregister())
    vi.useRealTimers()
  }
})
