import { screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import type { CrdDefinition } from '@/data/types'
import { deferred, flush, renderWithApp } from '@/test/render'
import { CustomResourceListPage } from './CustomResourceListPage'

const crdName = 'widgets.example.test'
const tab = { id: crdName, kind: 'instances', title: 'Widgets', props: { crdName } }

function renderList() {
  const definitions = deferred<CrdDefinition[]>()
  const { user } = renderWithApp(<CustomResourceListPage tab={tab} />, {
    providers: { crd: {
      listCrds: () => definitions.promise,
      listCustomResources: async () => [{ name: 'first', crdName, status: '', age: '1h', extra: {} }],
    } },
  })
  return { user, definitions }
}

it('waits for the definition so the first click opens YAML', async () => {
  const { user, definitions } = renderList()
  await flush()
  expect(screen.queryByText('first')).toBeNull()
  expect(screen.getByText(`Loading ${crdName}…`)).toBeTruthy()
  definitions.resolve([{
    name: crdName, kind: 'Widget', group: 'example.test', versions: ['v1'],
    scope: 'Cluster', shortNames: [], age: '1h', printerColumns: [],
  }])
  await user.click(await screen.findByText('first'))
  expect(useLayoutStore.getState().activeTabId).toBe('yaml:example.test/v1/Widget:-/first')
})

it('shows the definition failure instead of rows', async () => {
  const { definitions } = renderList()
  definitions.reject(new Error('Definition request failed'))
  await flush()
  expect(screen.queryByText('first')).toBeNull()
  expect(screen.getByText('Definition request failed')).toBeTruthy()
})
