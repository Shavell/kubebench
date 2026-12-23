import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { ApiError } from '@/data/apiClient'
import { notify } from '@/shared/notify'
import { renderWithApp } from '@/test/render'
import { storageData } from '../data'
import type { CreateResult, PvcSummary } from '../data/types'
import { ExpandPvcDialog } from '../pages/ExpandPvcDialog'
import { PvcWizard } from './PvcWizard'

// Storage changes (design §7.6): the claim wizard validates with a dry run
// and creates only a valid claim, once, with what the form shows; the
// expand dialog only lets a claim grow.

const tab = { id: 'pvc-wizard-1', title: 'New PersistentVolumeClaim', kind: 'storage-pvc-wizard', props: { namespace: 'shop' } }
const created: CreateResult = { apiVersion: 'v1', kind: 'PersistentVolumeClaim', namespace: 'shop', name: 'data', dryRun: false }

function openWizard(role: 'viewer' | 'operator' = 'operator') {
  const create = vi.spyOn(storageData(), 'createPvc').mockImplementation(async (_request, options) => ({ ...created, dryRun: Boolean(options?.dryRun) }))
  const success = vi.spyOn(notify, 'success')
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<PvcWizard tab={tab} />, { role, providers: { cluster: { listNamespaces: async () => [] } } })
  const tabOpen = () => useLayoutStore.getState().tabs.some((t) => t.id === tab.id)
  return { ...view, create, success, tabOpen }
}

const button = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement
const nameField = () => screen.getByRole('textbox', { name: /^Name/ }) as HTMLInputElement
const sizeField = () => screen.getByRole('textbox', { name: /^Size/ }) as HTMLInputElement

describe('PVC wizard', () => {
  it('sends nothing while the form is invalid, and says why', async () => {
    const { user, create } = openWizard()
    await user.click(button('Validate'))
    await user.click(button('Create'))
    expect(create).not.toHaveBeenCalled()
    expect(screen.getAllByText(/is required/).length).toBeGreaterThan(0)
  })

  it('validates with a dry run of the claim the form describes, without creating it', async () => {
    const { user, create, success, tabOpen } = openWizard()
    await user.type(nameField(), 'data')
    fireEvent.change(sizeField(), { target: { value: '5' } })
    await user.click(button('Validate'))
    expect(await screen.findByText(/the cluster accepted the object in a dry run/)).toBeTruthy()
    expect(create).toHaveBeenCalledTimes(1)
    expect(create).toHaveBeenCalledWith(
      expect.objectContaining({ namespace: 'shop', name: 'data', size: '5Gi', accessModes: ['ReadWriteOnce'] }),
      { dryRun: true },
    )
    expect(success).not.toHaveBeenCalled()
    expect(tabOpen()).toBe(true)
  })

  it('drops a validation result once the form changes', async () => {
    const { user } = openWizard()
    await user.type(nameField(), 'data')
    await user.click(button('Validate'))
    await screen.findByText(/the cluster accepted the object in a dry run/)
    await user.type(nameField(), '-2')
    expect(screen.queryByText(/the cluster accepted the object in a dry run/)).toBeNull()
  })

  it('creates the claim once and closes the wizard', async () => {
    const { user, create, success, tabOpen } = openWizard()
    await user.type(nameField(), 'data')
    await user.click(button('Create'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('PersistentVolumeClaim data created.', expect.anything()))
    expect(create).toHaveBeenCalledTimes(1)
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ namespace: 'shop', name: 'data', size: '1Gi' }), { dryRun: false })
    expect(tabOpen()).toBe(false)
  })

  it('keeps the wizard open with the reason when the cluster refuses', async () => {
    const { user, create, success, tabOpen } = openWizard()
    create.mockRejectedValue(new ApiError(403, 'kubernetes', 'persistentvolumeclaims is forbidden: exceeded quota'))
    await user.type(nameField(), 'data')
    await user.click(button('Create'))
    expect(await screen.findByText(/exceeded quota/)).toBeTruthy()
    expect(success).not.toHaveBeenCalled()
    expect(tabOpen()).toBe(true)
    expect(nameField().value).toBe('data')
  })

  it('lets a viewer validate but not create, also not with Enter', async () => {
    const { user, create } = openWizard('viewer')
    await user.type(nameField(), 'data{Enter}')
    expect(create).not.toHaveBeenCalled()
    expect(button('Create').disabled).toBe(true)
    await user.click(button('Validate'))
    await screen.findByText(/the cluster accepted the object in a dry run/)
    expect(create).toHaveBeenCalledTimes(1)
    expect(create.mock.calls[0][1]).toEqual({ dryRun: true })
  })
})

describe('Expand PVC dialog', () => {
  const pvc = {
    namespace: 'shop', name: 'data', storageClass: 'fast', requested: '10Gi', capacity: '10Gi',
    requestedBytes: 10 * 2 ** 30, capacityBytes: 10 * 2 ** 30,
  } as PvcSummary

  function openDialog() {
    const resize = vi.spyOn(storageData(), 'resizePvc').mockResolvedValue(pvc)
    const onClose = vi.fn()
    const view = renderWithApp(<ExpandPvcDialog pvc={pvc} onClose={onClose} />)
    const size = within(screen.getByRole('dialog')).getByRole('textbox', { name: /New size/ }) as HTMLInputElement
    return { ...view, resize, onClose, size }
  }

  it('starts at the current size and refuses to send anything that does not grow', async () => {
    const { user, resize, size } = openDialog()
    expect(size.value).toBe('10')
    expect(button('Expand').disabled).toBe(true)
    fireEvent.change(size, { target: { value: '9' } })
    expect(screen.getByText('Must be larger than 10Gi')).toBeTruthy()
    await user.click(button('Expand'))
    fireEvent.submit(size.closest('form')!)
    expect(resize).not.toHaveBeenCalled()
  })

  it('expands once to the size entered and closes', async () => {
    const { user, resize, onClose, size } = openDialog()
    const success = vi.spyOn(notify, 'success')
    fireEvent.change(size, { target: { value: '20' } })
    await user.click(button('Expand'))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(resize).toHaveBeenCalledTimes(1)
    expect(resize).toHaveBeenCalledWith('shop', 'data', '20Gi')
    expect(success).toHaveBeenCalledWith('data is being expanded to 20Gi.')
  })

  it('stays open with the reason when the expansion is refused', async () => {
    const { user, resize, onClose, size } = openDialog()
    resize.mockRejectedValue(new ApiError(409, 'conflict', 'the StorageClass does not allow volume expansion'))
    fireEvent.change(size, { target: { value: '20' } })
    await user.click(button('Expand'))
    expect(await screen.findByText(/does not allow volume expansion/)).toBeTruthy()
    expect(onClose).not.toHaveBeenCalled()
  })
})
