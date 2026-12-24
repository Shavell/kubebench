import { act } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { ALL_NAMESPACES, useContextStore } from '@/core/store/contextStore'
import { refreshTopics } from '@/data/invalidation'
import { flush, renderWithApp } from '@/test/render'
import { helmData } from './data'
import { HelmSidebar } from './HelmSidebar'

afterEach(() => useContextStore.getState().setNamespace(ALL_NAMESPACES))

it('lists, and refreshes on changes to, the releases of the selected namespace only', async () => {
  useContextStore.getState().setNamespace('shop')
  const list = vi.spyOn(helmData(), 'listReleases').mockResolvedValue([])
  vi.spyOn(helmData(), 'listRepos').mockResolvedValue([])
  renderWithApp(<HelmSidebar />)
  await flush()
  expect(list).toHaveBeenCalledTimes(1)
  expect(list).toHaveBeenLastCalledWith('shop')

  act(() => refreshTopics([{ topic: 'secrets', namespace: 'kube-system' }]))
  await flush()
  expect(list).toHaveBeenCalledTimes(1)

  act(() => refreshTopics([{ topic: 'secrets', namespace: 'shop' }]))
  await flush()
  expect(list).toHaveBeenCalledTimes(2)
  expect(list).toHaveBeenLastCalledWith('shop')
})
