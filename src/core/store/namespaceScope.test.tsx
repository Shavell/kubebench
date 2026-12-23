import { expect, it } from 'vitest'
import type { DataMode } from '@/data/mode'
import { useContextStore } from './contextStore'
import { namespaceScope, useNamespacePrefsStore } from './namespacePrefsStore'
import { initNamespace, useLastNamespaceStore } from './namespaceStart'

const mode = (id: number, name: string): DataMode =>
  ({ mode: 'live', context: 'ctx', user: 'ada', cluster: { id, name, environment: '', readOnly: false } }) as DataMode

/** What a release that kept the preferences by cluster name stored. */
function storedByName() {
  localStorage.setItem('kubebench.namespaces', JSON.stringify({
    state: { byScope: { 'live:ada@prod': { pinned: ['shop'], hidden: ['kube-system'] } } },
    version: 0,
  }))
  localStorage.setItem('kubebench.lastNamespace', JSON.stringify({
    state: { byScope: { 'live:ada@prod': 'shop' } },
    version: 0,
  }))
}

it('keeps the preferences of a cluster across a rename', () => {
  const before = namespaceScope(mode(7, 'prod'))
  expect(namespaceScope(mode(7, 'production'))).toBe(before)
  expect(namespaceScope(mode(8, 'prod'))).not.toBe(before)
})

it('moves preferences stored by name to the cluster ID once', async () => {
  storedByName()
  await useNamespacePrefsStore.persist.rehydrate()
  await useLastNamespaceStore.persist.rehydrate()

  initNamespace(mode(7, 'prod'))

  const scope = namespaceScope(mode(7, 'prod'))
  expect(useNamespacePrefsStore.getState().byScope[scope]).toEqual({ pinned: ['shop'], hidden: ['kube-system'] })
  expect(useContextStore.getState().namespace).toBe('shop')
  // A new cluster that takes the name later does not get them too.
  initNamespace(mode(9, 'prod'))
  expect(useNamespacePrefsStore.getState().byScope[namespaceScope(mode(9, 'prod'))]).toBeUndefined()
  expect(useLastNamespaceStore.getState().byScope[namespaceScope(mode(9, 'prod'))]).toBeUndefined()
})

it('remembers a later choice under the cluster ID', () => {
  initNamespace(mode(7, 'prod'))
  useContextStore.getState().setNamespace('billing')
  expect(useLastNamespaceStore.getState().byScope[namespaceScope(mode(7, 'renamed'))]).toBe('billing')
})
