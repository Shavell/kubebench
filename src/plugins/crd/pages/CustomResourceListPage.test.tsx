import { screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { ApiError } from '@/data/apiClient'
import type { CrdDefinition } from '@/data/types'
import { deferred, flush, renderWithApp } from '@/test/render'
import { CustomResourceListPage } from './CustomResourceListPage'

const crdName = 'widgets.example.test'
const tab = { id: crdName, kind: 'instances', title: 'Widgets', props: { crdName } }

function renderList() {
  const definition = deferred<CrdDefinition>()
  const requested: string[] = []
  const { user } = renderWithApp(<CustomResourceListPage tab={tab} />, {
    providers: { crd: {
      // The page reads its one definition, never the list of every CRD.
      listCrds: () => Promise.reject(new Error('listed every CRD')),
      getCrd: (name) => {
        requested.push(name)
        return definition.promise
      },
      listCustomResources: async () => [{ name: 'first', crdName, status: '', age: '1h', extra: {} }],
    } },
  })
  return { user, definition, requested }
}

it('waits for the definition so the first click opens YAML', async () => {
  const { user, definition, requested } = renderList()
  await flush()
  expect(screen.queryByText('first')).toBeNull()
  expect(screen.getByText(`Loading ${crdName}…`)).toBeTruthy()
  definition.resolve({
    name: crdName, kind: 'Widget', group: 'example.test', versions: ['v1'],
    scope: 'Cluster', shortNames: [], age: '1h', printerColumns: [],
  })
  await user.click(await screen.findByText('first'))
  expect(useLayoutStore.getState().activeTabId).toBe('yaml:example.test/v1/Widget:-/first')
  expect(requested).toEqual([crdName])
})

it('shows the definition failure instead of rows', async () => {
  const { definition } = renderList()
  definition.reject(new Error('Definition request failed'))
  await flush()
  expect(screen.queryByText('first')).toBeNull()
  expect(screen.getByText('Definition request failed')).toBeTruthy()
})

it('shows a definition the user may not read as unavailable', async () => {
  const { definition } = renderList()
  definition.reject(new ApiError(403, 'kubernetes', 'customresourcedefinitions.apiextensions.k8s.io "widgets.example.test" is forbidden'))
  await flush()
  expect(screen.queryByText('first')).toBeNull()
  expect(screen.getByText(/is forbidden/)).toBeTruthy()
})
