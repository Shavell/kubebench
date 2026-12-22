import { screen } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { dataMode } from '@/data/mode'
import type { ClusterEnvironment } from '@/data/types'
import { flush, renderWithApp } from '@/test/render'
import { ConfirmDialog, type ConfirmDialogProps } from './ConfirmDialog'

/** The active cluster as /api/info reports it; the dialog reads its environment. */
function activeCluster(environment: ClusterEnvironment | '') {
  dataMode.cluster = { id: 1, name: 'test', environment: environment as ClusterEnvironment, readOnly: false }
}

function open(props: Partial<ConfirmDialogProps> = {}, environment: ClusterEnvironment | '' = 'production') {
  const onConfirm = vi.fn(async () => {})
  const onClose = vi.fn()
  const view = renderWithApp(
    <ConfirmDialog open danger title="Delete web?" message="It is gone for good." confirmLabel="Delete" onConfirm={onConfirm} onClose={onClose} {...props} />,
  )
  // renderWithApp sets the session, which clears the cluster: set it afterwards.
  activeCluster(environment)
  view.rerender(
    <ConfirmDialog open danger title="Delete web?" message="It is gone for good." confirmLabel="Delete" onConfirm={onConfirm} onClose={onClose} {...props} />,
  )
  return { ...view, onConfirm, onClose }
}

const confirmButton = () => screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement
const phraseInput = () => screen.queryByRole('textbox', { name: /To confirm, type the text below/ }) as HTMLInputElement | null

describe('ConfirmDialog type-to-confirm', () => {
  it('on a production cluster, keeps the action disabled until the phrase is typed exactly, Enter included', async () => {
    const { user, onConfirm, onClose } = open({ confirmPhrase: 'web' }, 'production')
    expect(screen.getByText('This cluster is marked as production.')).toBeTruthy()
    const input = phraseInput()!
    expect(confirmButton().disabled).toBe(true)

    await user.type(input, 'we{Enter}')
    expect(onConfirm).not.toHaveBeenCalled()
    await user.type(input, 'b ')
    expect(confirmButton().disabled).toBe(true)
    await user.keyboard('{Enter}')
    expect(onConfirm).not.toHaveBeenCalled()

    await user.type(input, '{Backspace}{Enter}')
    expect(onConfirm).toHaveBeenCalledTimes(1)
    await flush()
    expect(onClose).toHaveBeenCalled()
  })

  it('asks for the phrase on any cluster with requirePhrase', async () => {
    const { user, onConfirm } = open({ confirmPhrase: 'shop', requirePhrase: true }, '')
    expect(screen.queryByText('This cluster is marked as production.')).toBeNull()
    expect(confirmButton().disabled).toBe(true)
    await user.click(confirmButton())
    expect(onConfirm).not.toHaveBeenCalled()
    await user.type(phraseInput()!, 'shop')
    await user.click(confirmButton())
    expect(onConfirm).toHaveBeenCalledTimes(1)
  })

  it('confirms right away outside production when no phrase is required', async () => {
    for (const environment of ['', 'staging', 'development'] as const) {
      const { user, onConfirm, unmount } = open({ confirmPhrase: 'web' }, environment)
      expect(phraseInput()).toBeNull()
      expect(confirmButton().disabled).toBe(false)
      await user.click(confirmButton())
      expect(onConfirm).toHaveBeenCalledTimes(1)
      unmount()
    }
  })

  it('stays open with the reason when the action fails', async () => {
    const onConfirm = vi.fn(async () => {
      throw new Error('admission webhook denied the request')
    })
    const { user, onClose } = open({ confirmPhrase: 'web', onConfirm }, 'production')
    await user.type(phraseInput()!, 'web')
    await user.click(confirmButton())
    expect(screen.getByRole('alert').textContent).toContain('admission webhook denied the request')
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByRole('alertdialog')).toBeTruthy()
    // It can be tried again without typing the phrase anew.
    expect(confirmButton().disabled).toBe(false)
  })

  it('forgets the typed phrase when it is opened again', async () => {
    function Host() {
      const [isOpen, setOpen] = useState(true)
      return (
        <>
          <button onClick={() => setOpen(true)}>Open again</button>
          <ConfirmDialog
            open={isOpen}
            danger
            title="Delete web?"
            message="It is gone for good."
            confirmLabel="Delete"
            confirmPhrase="web"
            onConfirm={() => {}}
            onClose={() => setOpen(false)}
          />
        </>
      )
    }
    const { user, rerender } = renderWithApp(<Host />)
    activeCluster('production')
    rerender(<Host />)
    await user.type(phraseInput()!, 'web')
    expect(confirmButton().disabled).toBe(false)
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('alertdialog')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Open again' }))
    expect(phraseInput()!.value).toBe('')
    expect(confirmButton().disabled).toBe(true)
  })
})
