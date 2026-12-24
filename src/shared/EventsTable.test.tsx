import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { renderWithApp } from '@/test/render'
import { EventsTable } from './EventsTable'

const event = { type: 'Warning' as const, reason: 'BackOff', message: 'restarting', age: '1m', count: 2, source: 'kubelet' }

it("sends the object's UID with the events request", async () => {
  const listEvents = vi.fn(async () => [event])
  const { rerender } = renderWithApp(<EventsTable kind="Pod" namespace="shop" name="web-1" uid="uid-1" />, {
    providers: { cluster: { listEvents } },
  })
  expect(await screen.findByText('restarting')).toBeTruthy()
  expect(listEvents).toHaveBeenLastCalledWith('Pod', 'shop', 'web-1', 'uid-1')
  // A new incarnation of the object reads its own events.
  rerender(<EventsTable kind="Pod" namespace="shop" name="web-1" uid="uid-2" />)
  await vi.waitFor(() => expect(listEvents).toHaveBeenLastCalledWith('Pod', 'shop', 'web-1', 'uid-2'))
})

it('leaves the UID to the server when the object has none', async () => {
  const listEvents = vi.fn(async () => [event])
  renderWithApp(<EventsTable kind="Node" namespace={null} name="kb-worker-1" />, { providers: { cluster: { listEvents } } })
  expect(await screen.findByText('restarting')).toBeTruthy()
  expect(listEvents).toHaveBeenLastCalledWith('Node', null, 'kb-worker-1', undefined)
})
