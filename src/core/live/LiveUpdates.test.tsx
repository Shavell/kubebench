import { act, render } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { useSettingsStore } from '@/core/store/settingsStore'
import { ApiError } from '@/data/apiClient'
import type { WatchHandlers } from '@/data/streams'
import { DataContext } from '@/data/DataContext'
import { clusterPin } from '@/data/clusterPin'
import { registerQuery } from '@/data/invalidation'
import { fakeProviders } from '@/test/render'
import { LiveUpdates } from './LiveUpdates'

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
