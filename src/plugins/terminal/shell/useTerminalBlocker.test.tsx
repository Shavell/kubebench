import { act, screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { mockServerInfo } from '@/data/mock/mockSession'
import { dataModeFromInfo, setDataMode } from '@/data/mode'
import { Unavailable } from '@/shared/Unavailable'
import { renderWithApp } from '@/test/render'
import { useTerminalBlocker } from './useTerminalBlocker'

function Blocker() {
  const blocker = useTerminalBlocker()
  return blocker ? <Unavailable code={blocker.code} reason={blocker.reason} /> : <p>open</p>
}

/** The session facts of a live cluster whose exec capability is as given. */
function liveExec(exec: boolean, probeIncomplete: boolean): void {
  const info = mockServerInfo()
  act(() => setDataMode(dataModeFromInfo('live', { ...info, capabilities: { ...info.capabilities, exec, probeIncomplete } })))
}

it('shows exec the probe could not check yet as retrying, not as refused', () => {
  renderWithApp(<Blocker />)
  liveExec(false, true)
  expect(screen.getByRole('status').textContent).toContain('Not checked yet')
  expect(screen.getByRole('status').textContent).toContain('checks again in the background')
  expect(screen.getByRole('status').textContent).not.toContain('cannot run commands')

  liveExec(false, false)
  expect(screen.getByRole('status').textContent).toContain('cannot run commands')
  liveExec(true, false)
  expect(screen.getByText('open')).toBeTruthy()
})

it('explains an unchecked capability error with the retrying state', () => {
  renderWithApp(<Unavailable code="capability_unchecked" />)
  expect(screen.getByRole('status').textContent).toContain('Not checked yet')
})
