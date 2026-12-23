import { ApiError } from '@/data/apiClient'
import { act, fireEvent, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { deferred, flush, renderWithApp } from '@/test/render'
import { notesData } from '../data'
import type { Note } from '../data/types'
import { NoteEditor } from './NoteEditor'

const tabId = 'note:7'
const note: Note = {
  id: 7,
  visibility: 'personal',
  clusterId: 1,
  clusterName: 'test',
  resource: null,
  title: 'Runbook',
  body: 'first',
  tags: [],
  pinned: false,
  version: 1,
  createdBy: 'admin',
  createdAt: '2026-01-01T00:00:00Z',
  updatedBy: 'admin',
  updatedAt: '2026-01-01T00:00:00Z',
}

function atEditor() {
  useLayoutStore.getState().openTab({ id: tabId, title: 'Runbook', kind: 'notes-editor', props: { id: note.id } })
  const update = vi.spyOn(notesData(), 'update')
  const view = renderWithApp(<NoteEditor tabId={tabId} note={note} />)
  return { ...view, update }
}

const body = () => screen.getByRole('textbox', { name: 'Note text (Markdown)' }) as HTMLTextAreaElement
const title = () => screen.getByRole('textbox', { name: /^Title/ }) as HTMLInputElement
const typeBody = (text: string) => fireEvent.change(body(), { target: { value: text } })
const dirty = () => useLayoutStore.getState().tabs.find((t) => t.id === tabId)?.dirty

describe('note editor while saving', () => {
  it('locks the inputs until the save has answered', async () => {
    const { user, update } = atEditor()
    const answer = deferred<Note>()
    update.mockReturnValueOnce(answer.promise)
    typeBody('second')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(body().readOnly).toBe(true)
    expect(title().disabled).toBe(true)
    expect((screen.getByRole('textbox', { name: /^Tags/ }) as HTMLInputElement).disabled).toBe(true)

    answer.resolve({ ...note, body: 'second', version: 2 })
    await flush()
    expect(body().readOnly).toBe(false)
    expect(title().disabled).toBe(false)
    // The saved text stays until the list is re-read, never the older copy of the note.
    expect(body().value).toBe('second')
    expect(dirty()).toBe(false)
  })

  it('keeps text typed while a save was running, and the tab stays dirty', async () => {
    const { user, update, rerender } = atEditor()
    const answer = deferred<Note>()
    update.mockReturnValueOnce(answer.promise)
    typeBody('second')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    // Switching tabs remounts the editor while the request is still out.
    rerender(<></>)
    rerender(<NoteEditor tabId={tabId} note={note} />)
    typeBody('second and third')

    answer.resolve({ ...note, body: 'second', version: 2 })
    await flush()
    expect(body().value).toBe('second and third')
    expect(dirty()).toBe(true)

    // The next save is based on the version that was just saved.
    update.mockResolvedValueOnce({ ...note, body: 'second and third', version: 3 })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(update.mock.calls[1][2]).toBe(2)
    await flush()
    expect(dirty()).toBe(false)
  })

  it('does not take back text typed while a save ran into a conflict', async () => {
    const { user, update, rerender } = atEditor()
    const answer = deferred<Note>()
    update.mockReturnValueOnce(answer.promise)
    typeBody('second')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    rerender(<></>)
    rerender(<NoteEditor tabId={tabId} note={note} />)
    typeBody('second and third')

    act(() => answer.reject(new ApiError(409, 'conflict', 'changed meanwhile')))
    await flush()
    expect(screen.getByRole('alert').textContent).toContain('changed since you opened it')
    expect(body().value).toBe('second and third')
    expect(dirty()).toBe(true)
  })
})
