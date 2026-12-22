import { screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { renderWithApp } from '@/test/render'
import { helmData } from '../data'
import { ReleaseDetailPage } from './ReleaseDetailPage'

const tab = { id: 'release-1', title: 'podinfo', kind: 'helm-release', props: { namespace: 'default', name: 'podinfo' } }
const release = {
  name: 'podinfo',
  namespace: 'default',
  chart: 'podinfo',
  chartVersion: '1.0.0',
  appVersion: '1.0.0',
  revision: 1,
  status: 'deployed',
  updated: '',
  description: '',
  firstDeployed: '',
  chartInfo: { name: 'podinfo', version: '1.0.0', appVersion: '1.0.0', description: '', home: '', icon: '', sources: [], keywords: [], kubeVersion: '', deprecated: false },
  hooks: [],
  history: [],
}

async function openNotes(role: 'viewer' | 'operator') {
  const data = helmData()
  vi.spyOn(data, 'getRelease').mockResolvedValue(release as never)
  const getNotes = vi.spyOn(data, 'getNotes').mockResolvedValue('Visit http://podinfo.local')
  useLayoutStore.getState().openTab(tab)
  const { user } = renderWithApp(<ReleaseDetailPage tab={tab} />, { role })
  await user.click(await screen.findByRole('tab', { name: 'Notes' }))
  return getNotes
}

describe('Helm release notes', () => {
  it('asks a viewer for exec instead of loading the notes', async () => {
    const getNotes = await openNotes('viewer')
    expect(await screen.findByText(/notes are rendered from the values/i)).toBeTruthy()
    expect(getNotes).not.toHaveBeenCalled()
  })

  it('loads the notes for a role with exec', async () => {
    const getNotes = await openNotes('operator')
    expect(await screen.findByText('Visit http://podinfo.local')).toBeTruthy()
    expect(getNotes).toHaveBeenCalledWith('default', 'podinfo')
  })
})

describe('Helm release in a pending state', () => {
  it('explains how to recover and blocks the upgrade', async () => {
    vi.spyOn(helmData(), 'getRelease').mockResolvedValue({ ...release, revision: 2, status: 'pending-upgrade' } as never)
    useLayoutStore.getState().openTab(tab)
    renderWithApp(<ReleaseDetailPage tab={tab} />, { role: 'operator' })
    expect(await screen.findByText(/is pending-upgrade/)).toBeTruthy()
    screen.getByText(/roll the release back/)
    const upgrade = screen.getByRole('button', { name: 'Upgrade' }) as HTMLButtonElement
    expect(upgrade.disabled).toBe(true)
  })

  it('shows no notice for a deployed release', async () => {
    vi.spyOn(helmData(), 'getRelease').mockResolvedValue(release as never)
    useLayoutStore.getState().openTab(tab)
    renderWithApp(<ReleaseDetailPage tab={tab} />, { role: 'operator' })
    await screen.findByRole('tab', { name: 'Overview' })
    expect(screen.queryByText(/roll the release back/)).toBeNull()
  })
})
