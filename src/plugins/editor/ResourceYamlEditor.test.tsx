import { fireEvent, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import type { ApplyResult, ObjectRef } from '@/data/types'
import { deferred, flush, renderWithApp } from '@/test/render'
import { ResourceYamlEditor } from './ResourceYamlEditor'

const target: ObjectRef = { apiVersion: 'v1', kind: 'ConfigMap', namespace: 'shop', name: 'settings' }
const live = 'metadata:\n  name: settings\ndata:\n  mode: a\n'
const applied: ApplyResult[] = [{ apiVersion: 'v1', kind: 'ConfigMap', namespace: 'shop', name: 'settings', action: 'configured' }]

/** Opens the editor, edits the text and moves on to the review, where Apply is. */
async function openReview(editYaml: () => Promise<ApplyResult[]>) {
  const getYaml = vi.fn().mockResolvedValue(live)
  const getYamlDocument = vi.fn().mockResolvedValue({ yaml: live, resourceVersion: '7' })
  // A tab session lives only while its tab is open.
  useLayoutStore.getState().openTab({ id: 'tab-1', title: 'settings', kind: 'yaml' })
  const view = renderWithApp(<ResourceYamlEditor tabId="tab-1" target={target} />, {
    providers: { cluster: { getYaml, getYamlDocument, editYaml: vi.fn(editYaml) } },
  })
  const edit = await screen.findByRole('button', { name: 'Edit' })
  await vi.waitFor(() => expect((edit as HTMLButtonElement).disabled).toBe(false))
  await view.user.click(edit)
  await screen.findByRole('button', { name: 'Review changes' })
  const box = screen.getByRole('textbox', { name: 'YAML of settings' })
  fireEvent.change(box, { target: { value: live.replace('mode: a', 'mode: b') } })
  await view.user.click(screen.getByRole('button', { name: 'Review changes' }))
  return view
}

describe('YAML editor', () => {
  it('stays read-only after remount while the apply is running', async () => {
    const answer = deferred<ApplyResult[]>()
    const { user, rerender } = await openReview(() => answer.promise)
    const box = () => screen.getByRole('textbox', { name: 'modified' }) as HTMLTextAreaElement
    expect(box().readOnly).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Apply' }))
    expect(box().readOnly).toBe(true)

    rerender(<></>)
    rerender(<ResourceYamlEditor tabId="tab-1" target={target} />)
    expect(box().readOnly).toBe(true)
    expect((screen.getByRole('button', { name: 'Apply' }) as HTMLButtonElement).disabled).toBe(true)
    answer.resolve(applied)
    await flush()
    screen.getByRole('button', { name: 'Edit' })
    expect(screen.queryByRole('button', { name: 'Apply' })).toBeNull()
  })

  it('leaves an identical draft and its own apply locked when a closed tab answers', async () => {
    const old = deferred<ApplyResult[]>()
    const first = await openReview(() => old.promise)
    await first.user.click(screen.getByRole('button', { name: 'Apply' }))
    first.unmount()
    useLayoutStore.getState().closeTab('tab-1')
    useLayoutStore.getState().resolvePendingClose(true)

    const answer = deferred<ApplyResult[]>()
    const { user } = await openReview(() => answer.promise)
    await user.click(screen.getByRole('button', { name: 'Apply' }))
    old.resolve(applied)
    await flush()

    const draft = screen.getByRole('textbox', { name: 'modified' }) as HTMLTextAreaElement
    expect(draft.value).toBe(live.replace('mode: a', 'mode: b'))
    expect(draft.readOnly).toBe(true)
    answer.resolve(applied)
    await flush()
  })

  it('keeps text edited while the apply was running instead of closing the editor', async () => {
    const answer = deferred<ApplyResult[]>()
    const { user } = await openReview(() => answer.promise)
    await user.click(screen.getByRole('button', { name: 'Apply' }))

    const later = live.replace('mode: a', 'mode: c')
    fireEvent.change(screen.getByRole('textbox', { name: 'modified' }), { target: { value: later } })
    answer.resolve(applied)
    await flush()

    expect((screen.getByRole('textbox', { name: 'modified' }) as HTMLTextAreaElement).value).toBe(later)
  })

  it('closes the editor after an apply of the text that was sent', async () => {
    const answer = deferred<ApplyResult[]>()
    const { user } = await openReview(() => answer.promise)
    await user.click(screen.getByRole('button', { name: 'Apply' }))
    answer.resolve(applied)

    expect(await screen.findByRole('button', { name: 'Edit' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Apply' })).toBeNull()
  })
})
