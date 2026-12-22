import { act, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { DataContext, QueryActivityContext } from '@/data/DataContext'
import { dataMode } from '@/data/mode'
import type { AccessReview } from '@/data/types'
import { deferred, fakeProviders, setSession } from '@/test/render'
import { forgetClusterAccess, useClusterAccess } from './clusterAccess'

function Control({ verb }: { verb: string }) {
  return <span>{useClusterAccess({ verb, resource: 'pods' })}</span>
}

afterEach(() => {
  vi.useRealTimers()
  forgetClusterAccess()
})

it('batches visible checks on expiry, retains answers while pending and retries failures', async () => {
  vi.useFakeTimers()
  setSession({ impersonation: { user: 'alice', groups: [] } })
  dataMode.cluster = { id: 1, name: 'test', environment: '', readOnly: false }
  const next = deferred<AccessReview>()
  const answer = (allowed: boolean) => ({ enforced: true, results: [{ allowed }, { allowed }] })
  const reviewAccess = vi.fn().mockResolvedValueOnce(answer(true)).mockReturnValueOnce(next.promise).mockResolvedValue(answer(false))
  const providers = fakeProviders({ cluster: { reviewAccess } })
  const page = (visible: boolean) => (
    <DataContext.Provider value={providers}>
      <QueryActivityContext.Provider value={visible}>
        <Control verb="patch" /><Control verb="patch" /><Control verb="delete" />
      </QueryActivityContext.Provider>
    </DataContext.Provider>
  )
  const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
  const view = render(page(true))
  await tick(59_999)
  expect(reviewAccess).toHaveBeenCalledTimes(1)
  expect(reviewAccess.mock.calls[0][0]).toHaveLength(2)
  await tick(1)
  expect(reviewAccess).toHaveBeenCalledTimes(2)
  expect(screen.getAllByText('allowed')).toHaveLength(3)
  await act(async () => next.reject(new Error('offline')))
  await tick(60_000)
  expect(screen.getAllByText('denied')).toHaveLength(3)
  view.rerender(page(false))
  await tick(120_000)
  expect(reviewAccess).toHaveBeenCalledTimes(3)
  const refresh = deferred<AccessReview>()
  reviewAccess.mockReturnValueOnce(refresh.promise)
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  view.rerender(page(true))
  await tick(60_000)
  expect(reviewAccess).toHaveBeenCalledTimes(3)
  visibility.mockReturnValue('visible')
  document.dispatchEvent(new Event('visibilitychange'))
  await tick(0)
  expect(reviewAccess).toHaveBeenCalledTimes(4)
  expect(screen.getAllByText('denied')).toHaveLength(3)
  await act(async () => refresh.resolve(answer(true)))
  expect(screen.getAllByText('allowed')).toHaveLength(3)
  view.unmount()
  await tick(60_000)
  expect(reviewAccess).toHaveBeenCalledTimes(4)
})
