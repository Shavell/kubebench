import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { ApiError } from '@/data/apiClient'
import { dataMode } from '@/data/mode'
import type { ApplyOptions, ApplyResult } from '@/data/types'
import { notify } from '@/shared/notify'
import { renderWithApp } from '@/test/render'
import { NewResourceTab } from './NewResourceTab'

// Creating objects from YAML (design §7.2): a dry run never changes
// anything, Apply sends the text on screen once, a refusal keeps the text,
// and taking over another manager's fields needs an explicit Force apply.

const tab = { id: 'new-1', title: 'New resource', kind: 'new-resource', props: { namespace: 'shop', kind: 'ConfigMap' } }
const manifest = 'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: settings\ndata:\n  mode: b\n'
const result = (extra: Partial<ApplyResult> = {}): ApplyResult => ({
  apiVersion: 'v1', kind: 'ConfigMap', namespace: 'shop', name: 'settings', ...extra,
})

function open(applyYaml: (text: string, options: ApplyOptions) => Promise<ApplyResult[]>, role: 'viewer' | 'operator' = 'operator') {
  const apply = vi.fn(applyYaml)
  const success = vi.spyOn(notify, 'success')
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<NewResourceTab tab={tab} />, {
    role,
    providers: { cluster: { applyYaml: apply, listNamespaces: async () => [] } },
  })
  const editor = screen.getByRole('textbox', { name: 'New resource' }) as HTMLTextAreaElement
  fireEvent.change(editor, { target: { value: manifest } })
  const dirty = () => useLayoutStore.getState().tabs.find((t) => t.id === tab.id)?.dirty ?? false
  return { ...view, apply, success, editor, dirty }
}

const button = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement

describe('New resource: dry run and apply', () => {
  it('starts from the template for the namespace of the tab', () => {
    renderWithApp(<NewResourceTab tab={tab} />, { providers: { cluster: { listNamespaces: async () => [] } } })
    const text = (screen.getByRole('textbox', { name: 'New resource' }) as HTMLTextAreaElement).value
    expect(text).toMatch(/kind: ConfigMap/)
    expect(text).toMatch(/namespace: shop/)
  })

  it('dry runs the text on screen without reporting a change', async () => {
    const { user, apply, success, dirty } = open(async () => [result({ action: 'created' })])
    await user.click(button('Dry run'))
    expect(await screen.findByText('1 would be created')).toBeTruthy()
    expect(apply).toHaveBeenCalledTimes(1)
    expect(apply).toHaveBeenCalledWith(manifest, { namespace: 'shop', dryRun: true, force: false })
    expect(success).not.toHaveBeenCalled()
    expect(dirty()).toBe(true)
  })

  it('applies the text on screen once and treats it as saved', async () => {
    const { user, apply, success, dirty } = open(async () => [result({ action: 'created' })])
    expect(dirty()).toBe(true)
    await user.click(button('Apply'))
    await waitFor(() => expect(success).toHaveBeenCalledTimes(1))
    expect(success.mock.calls[0][0]).toBe('Resources applied')
    expect(apply).toHaveBeenCalledTimes(1)
    expect(apply).toHaveBeenCalledWith(manifest, { namespace: 'shop', dryRun: false, force: false })
    expect(dirty()).toBe(false)
  })

  it('keeps the text and shows the reason when the apply is refused', async () => {
    const { user, editor, success, dirty } = open(async () => {
      throw new ApiError(403, 'kubernetes', 'configmaps is forbidden: User "kubebench:alice" cannot create resource "configmaps"')
    })
    await user.click(button('Apply'))
    expect(await screen.findByText(/forbidden/)).toBeTruthy()
    expect(success).not.toHaveBeenCalled()
    expect(editor.value).toBe(manifest)
    expect(dirty()).toBe(true)
  })

  it('does not report success when one of the objects failed', async () => {
    const { user, success, dirty } = open(async () => [
      result({ action: 'created' }),
      result({ name: 'other', error: 'admission webhook denied the request', code: 'kubernetes' }),
    ])
    await user.click(button('Apply'))
    expect(await screen.findByText(/admission webhook denied the request/)).toBeTruthy()
    expect(success).not.toHaveBeenCalled()
    expect(dirty()).toBe(true)
  })

  it('lets a viewer dry run but not apply', async () => {
    const { user, apply } = open(async () => [result({ action: 'created' })], 'viewer')
    expect(button('Apply').disabled).toBe(true)
    await user.click(button('Apply'))
    expect(apply).not.toHaveBeenCalled()
    expect(button('Dry run').disabled).toBe(false)
  })
})

describe('New resource: force apply', () => {
  const conflict = result({ error: 'Apply failed with 1 conflict: conflict with "kubectl": .data.mode', code: 'conflict' })

  it('forces only after the user confirms, with the object name on a production cluster', async () => {
    const answers = [[conflict], [result({ action: 'configured' })]]
    const { user, apply, success } = open(async () => answers.shift()!)
    dataMode.cluster = { id: 1, name: 'test', environment: 'production', readOnly: false }
    await user.click(button('Apply'))
    await user.click(await screen.findByRole('button', { name: 'Force apply' }))
    const dialog = screen.getByRole('alertdialog')
    within(dialog).getByText('Force apply settings?')
    const confirm = within(dialog).getByRole('button', { name: 'Force apply' }) as HTMLButtonElement
    expect(confirm.disabled).toBe(true)
    expect(apply).toHaveBeenCalledTimes(1)
    await user.type(within(dialog).getByRole('textbox', { name: /To confirm, type the text below/ }), 'settings')
    await user.click(confirm)
    await waitFor(() => expect(success).toHaveBeenCalledTimes(1))
    expect(apply).toHaveBeenCalledTimes(2)
    expect(apply).toHaveBeenLastCalledWith(manifest, { namespace: 'shop', dryRun: false, force: true })
  })

  it('sends nothing more when the force dialog is cancelled', async () => {
    const { user, apply } = open(async () => [conflict])
    await user.click(button('Apply'))
    await user.click(await screen.findByRole('button', { name: 'Force apply' }))
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(apply).toHaveBeenCalledTimes(1)
  })
})
