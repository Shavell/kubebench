import { screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'
import { OFF_STATUS, setLiveStatus } from '@/core/live/liveStore'
import { renderWithApp } from '@/test/render'
import { LiveItem } from './LiveItem'

afterEach(() => setLiveStatus(OFF_STATUS))

it('says when live updates reach only some views, and why', async () => {
  setLiveStatus({
    state: 'degraded',
    reason: 'too many live-update streams',
    polled: [
      { topic: 'persistentvolumeclaims', reason: 'too many live-update streams', overflow: false, pending: false },
      { topic: 'secrets', reason: '', overflow: false, pending: true },
    ],
    watched: ['pods'],
  })
  const { user } = renderWithApp(<LiveItem />)
  const button = screen.getByRole('button', { name: 'Partly live' })
  expect(button.title).toContain('(too many live-update streams); 2 resource types are refreshed on a timer')
  await user.click(button)
  expect(screen.getByRole('menu').textContent).toContain('waiting for live updates')
})
