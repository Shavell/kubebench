import { act, fireEvent, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { deferred, flush, renderWithApp } from '@/test/render'
import { helmData } from '../../data'
import type { HelmInstallResult } from '../../data'
import { InstallPage } from './InstallPage'

const tab = { id: 'install-1', title: 'Install', kind: 'helm-install' }
const release = { name: 'podinfo', namespace: 'default', revision: 1 }
const installResult = (manifest: string) => ({ release, manifest, notes: '' }) as unknown as HelmInstallResult

/** The wizard up to the values step, with the chart's defaults loaded. */
async function atValuesStep() {
  const data = helmData()
  vi.spyOn(data, 'chartValues').mockResolvedValue({
    chart: { name: 'podinfo', version: '1.0.0', appVersion: '1', description: '' },
    values: 'replicas: 1\n',
  } as never)
  const install = vi.spyOn(data, 'install')
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<InstallPage tab={tab} />)
  await view.user.selectOptions(screen.getByLabelText('Chart source'), 'oci')
  await view.user.type(screen.getByLabelText(/Chart reference/), 'oci://example.test/charts/podinfo')
  await view.user.click(screen.getByRole('button', { name: 'Next' }))
  await screen.findByRole('textbox', { name: 'Values' })
  return { ...view, install }
}

const editValues = (text: string) => fireEvent.change(screen.getByRole('textbox', { name: 'Values' }), { target: { value: text } })

describe('Helm install wizard', () => {
  it('disables Next as soon as a replacement upload starts', async () => {
    const data = helmData()
    const pending = deferred<Awaited<ReturnType<typeof data.uploadChart>>>()
    vi.spyOn(data, 'uploadChart').mockResolvedValueOnce({
      uploadId: 'a', expiresAt: '',
      chart: {
        name: 'a', version: '1', appVersion: '', description: '', home: '', icon: '',
        sources: [], keywords: [], kubeVersion: '', deprecated: false,
      },
    }).mockReturnValueOnce(pending.promise)
    useLayoutStore.getState().openTab(tab)
    const { user, container } = renderWithApp(<InstallPage tab={tab} />)
    await user.selectOptions(screen.getByLabelText('Chart source'), 'upload')
    const input = container.querySelector<HTMLInputElement>('input[type=file]')!
    await user.upload(input, new File(['a'], 'a.tgz'))
    const next = screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement
    expect(next.disabled).toBe(false)
    await user.upload(input, new File(['b'], 'b.tgz'))
    expect(next.disabled).toBe(true)
  })

  it('ignores defaults for a chart replaced while Next was loading', async () => {
    const data = helmData()
    const answer = deferred<Awaited<ReturnType<typeof data.chartValues>>>()
    vi.spyOn(data, 'chartValues').mockReturnValueOnce(answer.promise)
    useLayoutStore.getState().openTab(tab)
    const { user } = renderWithApp(<InstallPage tab={tab} />)
    await user.selectOptions(screen.getByLabelText('Chart source'), 'oci')
    const reference = screen.getByLabelText(/Chart reference/)
    fireEvent.change(reference, { target: { value: 'oci://example.test/a' } })
    await user.click(screen.getByRole('button', { name: 'Next' }))
    expect(data.chartValues).toHaveBeenCalledOnce()
    fireEvent.change(reference, { target: { value: 'oci://example.test/b' } })
    answer.resolve({
      chart: {
        name: 'a', version: '1', appVersion: '1', description: '', home: '', icon: '',
        sources: [], keywords: [], kubeVersion: '', deprecated: false,
      },
      values: '',
    })
    await flush()
    expect(screen.queryByRole('textbox', { name: 'Values' })).toBeNull()
    expect((screen.getByLabelText(/Chart reference/) as HTMLInputElement).value).toBe('oci://example.test/b')
  })

  it('keeps Back and Dry Run disabled across a remount until the preview arrives', async () => {
    const { user, install, rerender } = await atValuesStep()
    const answer = deferred<HelmInstallResult>()
    install.mockReturnValueOnce(answer.promise)
    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    rerender(<></>)
    rerender(<InstallPage tab={tab} />)
    for (const name of ['Back', 'Dry Run']) {
      expect((screen.getByRole('button', { name }) as HTMLButtonElement).disabled).toBe(true)
    }
    answer.resolve(installResult('manifest'))
    expect(await screen.findByRole('button', { name: 'Install' })).toBeTruthy()
  })

  it('ignores an old preview after choosing another chart before Next', async () => {
    const { user, install, rerender } = await atValuesStep()
    const answer = deferred<HelmInstallResult>()
    install.mockReturnValueOnce(answer.promise)
    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    rerender(<></>)
    rerender(<InstallPage tab={tab} />)
    // Invalidate the request, then restore the exact inputs it sent.
    editValues('replicas: 2\n')
    editValues('replicas: 1\n')
    await user.click(screen.getByRole('button', { name: 'Back' }))
    const other = 'oci://example.test/charts/other'
    fireEvent.change(screen.getByLabelText(/Chart reference/), { target: { value: other } })
    answer.resolve(installResult('old manifest'))
    await flush()
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect((screen.getByLabelText(/Chart reference/) as HTMLInputElement).value).toBe(other)
  })

  it('cannot install after the values changed while the dry run was running', async () => {
    const { user, install } = await atValuesStep()
    const answerA = deferred<HelmInstallResult>()
    install.mockReturnValueOnce(answerA.promise)

    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    editValues('replicas: 2\n')
    answerA.resolve(installResult('manifest of replicas 1'))
    await flush()

    // The preview of the old values is discarded: a new dry run is required.
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
    expect(screen.queryByText('Manifest')).toBeNull()
    expect((screen.getByRole('button', { name: 'Dry Run' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('installs exactly the values of the preview that was shown', async () => {
    const { user, install } = await atValuesStep()
    install.mockResolvedValueOnce(installResult('manifest of replicas 2'))
    editValues('replicas: 2\n')
    await user.click(screen.getByRole('button', { name: 'Dry Run' }))

    install.mockResolvedValueOnce(installResult('done'))
    await user.click(await screen.findByRole('button', { name: 'Install' }))

    expect(install).toHaveBeenCalledTimes(2)
    expect(install.mock.calls[0][0]).toMatchObject({ values: 'replicas: 2\n', dryRun: true })
    expect(install.mock.calls[1][0]).toMatchObject({ values: 'replicas: 2\n', dryRun: false })
  })

  it('also discards the preview when the release name changed meanwhile', async () => {
    const { user, install } = await atValuesStep()
    const answerA = deferred<HelmInstallResult>()
    install.mockReturnValueOnce(answerA.promise)

    await user.click(screen.getByRole('button', { name: 'Dry Run' }))
    fireEvent.change(screen.getByRole('textbox', { name: 'Release name' }), { target: { value: 'other' } })
    answerA.resolve(installResult('manifest'))
    await flush()

    expect((screen.getByRole('button', { name: 'Dry Run' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull()
  })

  describe('unsaved changes', () => {
    const tabState = () => useLayoutStore.getState().tabs.find((t) => t.id === tab.id)
    const close = () => act(() => useLayoutStore.getState().closeTab(tab.id))

    it('asks before closing once the loaded defaults were edited, not before', async () => {
      await atValuesStep()
      expect(tabState()?.dirty).toBeFalsy()
      editValues('replicas: 2\n')
      expect(tabState()?.dirty).toBe(true)
      close()
      expect(useLayoutStore.getState().pendingClose?.tabIds).toEqual([tab.id])
      act(() => useLayoutStore.getState().resolvePendingClose(false))
      editValues('replicas: 1\n')
      expect(tabState()?.dirty).toBe(false)
    })

    it('closes without asking after a successful install', async () => {
      const { user, install } = await atValuesStep()
      editValues('replicas: 2\n')
      install.mockResolvedValueOnce(installResult('manifest'))
      await user.click(screen.getByRole('button', { name: 'Dry Run' }))
      install.mockResolvedValueOnce(installResult('done'))
      await user.click(await screen.findByRole('button', { name: 'Install' }))
      await flush()
      expect(useLayoutStore.getState().pendingClose).toBeNull()
      expect(tabState()).toBeUndefined()
    })
  })
})
