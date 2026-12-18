import { screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { usePermission } from '@/core/permissions'
import { useLayoutStore } from '@/core/store/layoutStore'
import { deferred, fakeProviders, renderWithApp } from './render'

function Probe() {
  const write = usePermission('write')
  return <p>{write.allowed ? 'can write' : write.reason}</p>
}

describe('test helper', () => {
  it('renders in English with the role of the session', () => {
    renderWithApp(<Probe />, { role: 'viewer' })
    expect(screen.getByText('Your role on this cluster is viewer, which cannot change anything.')).toBeTruthy()
  })

  it('starts every test as an admin', () => {
    renderWithApp(<Probe />)
    expect(screen.getByText('can write')).toBeTruthy()
  })

  it('rejects calls the test did not fake', async () => {
    await expect(fakeProviders().cluster.listPods()).rejects.toThrow(/did not fake it/)
  })

  it('settles a deferred answer when the test says so', async () => {
    const answer = deferred<number>()
    answer.resolve(3)
    await expect(answer.promise).resolves.toBe(3)
  })

  it('resets stores between tests (1/2: leave a tab open)', () => {
    useLayoutStore.getState().openTab({ id: 'left-over', title: 'x', kind: 'x' })
    expect(useLayoutStore.getState().tabs).toHaveLength(1)
  })

  it('resets stores between tests (2/2: it is gone)', () => {
    expect(useLayoutStore.getState().tabs).toHaveLength(0)
  })
})
