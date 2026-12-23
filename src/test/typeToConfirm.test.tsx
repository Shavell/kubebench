import { screen, within } from '@testing-library/react'
import { cloneElement, type ReactElement } from 'react'
import { describe, expect, it, vi, type Mock } from 'vitest'
import { dataMode } from '@/data/mode'
import type { ClusterEntry, ClusterEnvironment } from '@/data/types'
import { SyncDialog } from '@/plugins/argocd/components/SyncDialog'
import { argoCd } from '@/plugins/argocd/data'
import { ApplicationDetailPage } from '@/plugins/argocd/pages/ApplicationDetailPage'
import { ClustersPage } from '@/plugins/clusters/ClustersPage'
import { UninstallDialog } from '@/plugins/helm/pages/release/UninstallDialog'
import { DeleteResourceDialog } from '@/plugins/workloads/editing/DeleteResourceDialog'
import { DeleteNamespaceDialog } from '@/plugins/workloads/ops/DeleteNamespaceDialog'
import { DeletePodsDialog } from '@/plugins/workloads/ops/DeletePodsDialog'
import { DrainNodeDialog } from '@/plugins/workloads/ops/DrainNodeDialog'
import { ForceDeletePodDialog } from '@/plugins/workloads/ops/ForceDeletePodDialog'
import { RollbackDialog } from '@/plugins/workloads/ops/RollbackDialog'
import { renderWithApp, type FakeProviders } from './render'

/**
 * The safety rule of destructive actions (CLAUDE.md "Permissions"): on a
 * production cluster nothing is deleted, drained or rolled back before the
 * user typed the phrase, neither by the button nor by Enter.
 */

function activeCluster(environment: ClusterEnvironment | '') {
  dataMode.cluster = { id: 1, name: 'test', environment: environment as ClusterEnvironment, readOnly: false }
}

const allowAll: FakeProviders['cluster'] = {
  reviewAccess: async (checks) => ({ enforced: true, results: checks.map(() => ({ allowed: true })) }),
}

interface Case {
  name: string
  /** Renders the dialog (or the page) and returns the mutation the confirm runs. */
  setup: () => { ui: ReactElement; providers?: FakeProviders; mutation: Mock }
  /** Opens the dialog when the page needs a click for it. */
  open?: (user: ReturnType<typeof renderWithApp>['user']) => Promise<void>
  phrase: string
  confirmLabel: string
}

const pods = [
  { namespace: 'shop', name: 'web-1' },
  { namespace: 'shop', name: 'web-2' },
]

async function guestbook() {
  const apps = await argoCd().listApplications()
  const app = apps.find((a) => a.name === 'guestbook') ?? apps[0]
  return { namespace: app.namespace, name: app.name }
}

const cases: Case[] = [
  {
    name: 'DeleteResourceDialog',
    setup: () => {
      const mutation = vi.fn(async () => {})
      return {
        ui: <DeleteResourceDialog target={{ apiVersion: 'apps/v1', kind: 'Deployment', namespace: 'shop', name: 'web' }} onClose={() => {}} />,
        providers: { cluster: { deleteResource: mutation } },
        mutation,
      }
    },
    phrase: 'web',
    confirmLabel: 'Delete',
  },
  {
    name: 'DeleteNamespaceDialog',
    setup: () => {
      const mutation = vi.fn(async () => {})
      return { ui: <DeleteNamespaceDialog name="shop" onClose={() => {}} />, providers: { workloadOps: { deleteNamespace: mutation } }, mutation }
    },
    phrase: 'shop',
    confirmLabel: 'Delete',
  },
  {
    name: 'DeletePodsDialog',
    setup: () => {
      const mutation = vi.fn(async () => [])
      return { ui: <DeletePodsDialog pods={pods} onClose={() => {}} />, providers: { workloadOps: { deletePods: mutation } }, mutation }
    },
    phrase: 'delete 2 pods',
    confirmLabel: 'Delete',
  },
  {
    name: 'DrainNodeDialog',
    setup: () => {
      const mutation = vi.fn(async () => ({ node: 'worker-1', cordoned: true, completed: true, evicted: [], failed: [], skipped: [] }))
      return {
        ui: <DrainNodeDialog node="worker-1" onClose={() => {}} onDrained={() => {}} />,
        providers: { workloadOps: { drainNode: mutation as never } },
        mutation,
      }
    },
    phrase: 'worker-1',
    confirmLabel: 'Drain',
  },
  {
    name: 'UninstallDialog',
    setup: () => {
      const mutation = vi.fn(async () => {})
      return { ui: <UninstallDialog namespace="shop" name="web" onConfirm={mutation} onClose={() => {}} />, mutation }
    },
    phrase: 'shop/web',
    confirmLabel: 'Uninstall',
  },
  {
    name: 'ForceDeletePodDialog',
    setup: () => {
      const mutation = vi.fn(async () => {})
      return {
        ui: <ForceDeletePodDialog pod={pods[0]} onClose={() => {}} />,
        providers: { workloadOps: { forceDeletePod: mutation } },
        mutation,
      }
    },
    phrase: 'web-1',
    confirmLabel: 'Force delete',
  },
  {
    name: 'RollbackDialog',
    setup: () => {
      const mutation = vi.fn(async () => {})
      const revision = { revision: 3, replicaSet: 'web-abc', images: ['web:1'], changeCause: '', created: '', replicas: 1, readyReplicas: 1, current: false }
      return {
        ui: <RollbackDialog deployment={{ namespace: 'shop', name: 'web' }} revision={revision} onClose={() => {}} />,
        providers: { workloadOps: { rollbackDeployment: mutation } },
        mutation,
      }
    },
    phrase: 'web',
    confirmLabel: 'Roll back',
  },
]

const argoCases: (Omit<Case, 'phrase' | 'setup' | 'open'> & {
  spy: 'deleteApplication' | 'rollbackApplication'
  open: (user: ReturnType<typeof renderWithApp>['user']) => Promise<void>
})[] = [
  {
    name: 'Argo CD delete',
    spy: 'deleteApplication',
    confirmLabel: 'Delete',
    open: async (user) => user.click(await screen.findByRole('button', { name: 'Delete' })),
  },
  {
    name: 'Argo CD rollback',
    spy: 'rollbackApplication',
    confirmLabel: 'Roll back',
    open: async (user) => {
      await user.click(await screen.findByRole('tab', { name: /History/ }))
      await user.click(screen.getAllByRole('button', { name: 'Roll back' })[0])
    },
  },
]

/** Asserts that nothing runs before the phrase is typed, then types it and confirms. */
async function expectPhraseGate(user: ReturnType<typeof renderWithApp>['user'], mutation: Mock, phrase: string, confirmLabel: string) {
  const dialog = screen.getByRole('alertdialog')
  const confirm = within(dialog).getByRole('button', { name: confirmLabel }) as HTMLButtonElement
  const input = within(dialog).getByRole('textbox', { name: /To confirm, type the text below/ })
  expect(confirm.disabled).toBe(true)

  await user.click(confirm)
  await user.type(input, `${phrase.slice(0, -1)}{Enter}`)
  await user.type(input, `${phrase.slice(-1)}x{Enter}`)
  expect(mutation).not.toHaveBeenCalled()
  expect(confirm.disabled).toBe(true)

  await user.type(input, '{Backspace}')
  expect(confirm.disabled).toBe(false)
  await user.click(confirm)
  expect(mutation).toHaveBeenCalledTimes(1)
}

describe('type-to-confirm on a production cluster', () => {
  it.each(cases)('$name runs nothing before the phrase is typed', async ({ setup, phrase, confirmLabel }) => {
    const { ui, providers, mutation } = setup()
    const { user, rerender } = renderWithApp(ui, { providers })
    // The session set by renderWithApp has no cluster: set it, then render again.
    activeCluster('production')
    rerender(cloneElement(ui))
    await expectPhraseGate(user, mutation, phrase, confirmLabel)
  })

  it.each(argoCases)('$name runs nothing before the phrase is typed', async ({ spy, open, confirmLabel }) => {
    const { namespace, name } = await guestbook()
    const mutation = vi.spyOn(argoCd(), spy).mockResolvedValue(undefined as never) as unknown as Mock
    const ui = <ApplicationDetailPage tab={{ id: 'app', title: name, kind: 'argocd-application', props: { namespace, name } }} />
    const { user } = renderWithApp(ui, { providers: { cluster: allowAll } })
    activeCluster('production')
    await open(user)
    await expectPhraseGate(user, mutation, `${namespace}/${name}`, confirmLabel)
  })

  it('Argo CD sync with prune runs nothing before the phrase is typed', async () => {
    const { namespace, name } = await guestbook()
    const app = await argoCd().getApplication(namespace, name)
    const mutation = vi.spyOn(argoCd(), 'syncApplication').mockResolvedValue(undefined as never) as unknown as Mock
    const { user } = renderWithApp(<SyncDialog app={app} onClose={() => {}} />)
    activeCluster('production')
    await user.click(screen.getByRole('checkbox', { name: /^Prune(?!Last)/ }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Sync' }))
    await expectPhraseGate(user, mutation, `${namespace}/${name}`, 'Sync')
    expect(mutation.mock.calls[0][2]).toMatchObject({ prune: true, dryRun: false })
  })
})

describe('removing a cluster entry', () => {
  const entry = (name: string, environment: ClusterEnvironment | undefined, active: boolean): ClusterEntry => ({
    // Distinct IDs: removal selects the entry by ID.
    id: [...name].reduce((n, c) => n * 31 + c.charCodeAt(0), 7),
    name,
    source: 'kubeconfig',
    active,
    environment,
  })

  async function removeFrom(clusters: ClusterEntry[], activeEnvironment: ClusterEnvironment | '', target: string) {
    const removeCluster = vi.fn(async () => {})
    const ui = <ClustersPage />
    const view = renderWithApp(ui, {
      providers: { inventory: { listClusters: async () => clusters, removeCluster } },
    })
    activeCluster(activeEnvironment)
    await view.user.click(await screen.findByRole('button', { name: `Remove ${target}` }))
    return { ...view, removeCluster }
  }

  it('asks for the name of an inactive production entry while a development cluster is active', async () => {
    const clusters = [entry('dev', 'development', true), entry('prod-eu', 'production', false)]
    const { user, removeCluster } = await removeFrom(clusters, 'development', 'prod-eu')
    await expectPhraseGate(user, removeCluster, 'prod-eu', 'Remove')
    expect(removeCluster).toHaveBeenCalledWith(clusters[1].id)
  })

  it('removes an inactive development entry without a phrase while a development cluster is active', async () => {
    const clusters = [entry('dev', 'development', true), entry('lab', 'development', false)]
    const { user, removeCluster } = await removeFrom(clusters, 'development', 'lab')
    expect(screen.queryByRole('textbox', { name: /To confirm, type the text below/ })).toBeNull()
    await user.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
    expect(removeCluster).toHaveBeenCalledWith(clusters[1].id)
  })

  it('still asks for the name of a development entry while the active cluster is production', async () => {
    const clusters = [entry('prod-eu', 'production', true), entry('lab', 'development', false)]
    const { user, removeCluster } = await removeFrom(clusters, 'production', 'lab')
    await expectPhraseGate(user, removeCluster, 'lab', 'Remove')
  })
})
