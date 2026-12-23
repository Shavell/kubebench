import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { refreshData, refreshTopics } from '@/data/DataContext'
import { renderWithApp } from '@/test/render'
import { ApplicationDetailPage } from './ApplicationDetailPage'

vi.mock('@/data/DataContext', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/data/DataContext')>()),
  refreshData: vi.fn(),
  refreshTopics: vi.fn(),
}))

const tab = { id: 'argocd-app', kind: 'argocd.application', title: 'helm-guestbook', props: { namespace: 'argocd', name: 'helm-guestbook' } }

it('follows a running operation by re-reading the application only', async () => {
  const intervals = vi.spyOn(window, 'setInterval')
  renderWithApp(<ApplicationDetailPage tab={tab} />)
  // The mock application has a running sync, which the page follows.
  await vi.waitFor(() => expect(intervals.mock.calls.some(([, ms]) => ms === 3000)).toBe(true))
  expect(screen.getByRole('button', { name: /^Sync/ })).toBeTruthy()

  const poll = intervals.mock.calls.find(([, ms]) => ms === 3000)
  vi.mocked(refreshData).mockClear()
  vi.mocked(refreshTopics).mockClear()
  ;(poll![0] as () => void)()

  expect(refreshData).not.toHaveBeenCalled()
  expect(refreshTopics).toHaveBeenCalledWith([{ topic: 'applications.argoproj.io', namespace: 'argocd' }])
})
