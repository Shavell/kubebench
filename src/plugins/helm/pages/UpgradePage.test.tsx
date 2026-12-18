import { fireEvent, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { deferred, flush, renderWithApp } from '@/test/render'
import { helmData } from '../data'
import type { HelmUpgradeResult } from '../data'
import { UpgradePage } from './UpgradePage'

const tab = { id: 'upgrade-1', title: 'Upgrade', kind: 'helm-upgrade', props: { namespace: 'default', name: 'podinfo' } }
const release = { name: 'podinfo', namespace: 'default', chart: 'podinfo', chartVersion: '1.0.0', revision: 2 }
const upgradeResult = (manifest: string) => ({ release, manifest, currentManifest: 'current', notes: '' }) as unknown as HelmUpgradeResult

async function atUpgradePage() {
  const data = helmData()
  vi.spyOn(data, 'getRelease').mockResolvedValue(release as never)
  vi.spyOn(data, 'getValues').mockResolvedValue('replicas: 1\n')
  vi.spyOn(data, 'searchCharts').mockResolvedValue([])
  const upgrade = vi.spyOn(data, 'upgrade')
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<UpgradePage tab={tab} />)
  const values = await screen.findByRole('textbox', { name: /Values for the upgrade/ })
  await vi.waitFor(() => expect((values as HTMLTextAreaElement).value).toBe('replicas: 1\n'))
  return { ...view, upgrade }
}

const editValues = (text: string) =>
  fireEvent.change(screen.getByRole('textbox', { name: /Values for the upgrade/ }), { target: { value: text } })
const diffTab = () => screen.getByRole('tab', { name: 'Manifest diff' })

describe('Helm upgrade page', () => {
  it('keeps a newer dry run busy when the previous one answers with matching inputs', async () => {
    const { user, upgrade, rerender } = await atUpgradePage()
    const old = deferred<HelmUpgradeResult>()
    const current = deferred<HelmUpgradeResult>()
    upgrade.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    rerender(<></>)
    rerender(<UpgradePage tab={tab} />)
    await screen.findByRole('textbox', { name: /Values for the upgrade/ })
    editValues('replicas: 2\n')
    editValues('replicas: 1\n')
    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    expect(upgrade).toHaveBeenCalledTimes(2)
    old.resolve(upgradeResult('old'))
    await flush()
    expect(diffTab().getAttribute('aria-selected')).toBe('false')
    expect((screen.getByRole('button', { name: 'Upgrade' }) as HTMLButtonElement).disabled).toBe(true)
    current.resolve(upgradeResult('current preview'))
    await flush()
    expect(diffTab().getAttribute('aria-selected')).toBe('true')
  })

  it('does not show the preview of old values after they changed while the dry run was running', async () => {
    const { user, upgrade } = await atUpgradePage()
    const answerA = deferred<HelmUpgradeResult>()
    upgrade.mockReturnValueOnce(answerA.promise)

    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    editValues('replicas: 2\n')
    answerA.resolve(upgradeResult('manifest of replicas 1'))
    await flush()

    expect(diffTab().getAttribute('aria-disabled') === 'true' || (diffTab() as HTMLButtonElement).disabled).toBe(true)
  })

  it('upgrades with the values on screen, never with those of a discarded preview', async () => {
    const { user, upgrade } = await atUpgradePage()
    const answerA = deferred<HelmUpgradeResult>()
    upgrade.mockReturnValueOnce(answerA.promise)

    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    editValues('replicas: 2\n')
    answerA.resolve(upgradeResult('manifest of replicas 1'))
    await flush()
    upgrade.mockResolvedValueOnce(upgradeResult('done'))
    await user.click(screen.getByRole('button', { name: 'Upgrade' }))

    expect(upgrade.mock.calls[1][2]).toMatchObject({ values: 'replicas: 2\n', dryRun: false })
  })

  it('shows the preview of a dry run made for the values on screen', async () => {
    const { user, upgrade } = await atUpgradePage()
    upgrade.mockResolvedValueOnce(upgradeResult('manifest of replicas 1'))

    await user.click(screen.getByRole('button', { name: 'Dry Run' }))

    await vi.waitFor(() => expect(diffTab().getAttribute('aria-selected')).toBe('true'))
  })
})
