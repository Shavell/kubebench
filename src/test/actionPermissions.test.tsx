import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { DataContext } from '@/data/DataContext'
import { dataMode } from '@/data/mode'
import type { AccessCheck, Deployment, K8sNode, Pod } from '@/data/types'
import { ContextMenuHost } from '@/shared/ContextMenuHost'
import { fakeProviders, setSession } from '@/test/render'
import { argoCd } from '@/plugins/argocd/data'
import { ApplicationDetailPage } from '@/plugins/argocd/pages/ApplicationDetailPage'
import { storageData } from '@/plugins/storage/data'
import type { PvcSummary } from '@/plugins/storage/data/types'
import { PvcListPage } from '@/plugins/storage/pages/PvcListPage'
import { DeploymentDetail } from '@/plugins/workloads/pages/detail/DeploymentDetail'
import { deploymentMenu, genericMenu } from '@/plugins/workloads/rowActions'
import { ListOpsActions } from '@/plugins/workloads/ops/ListOpsActions'
import { NodeOpsActions } from '@/plugins/workloads/ops/NodeOpsActions'
import { ObjectOpsActions } from '@/plugins/workloads/ops/ObjectOpsActions'

const ref = { kind: 'CronJob', apiVersion: 'batch/v1', namespace: 'shop', name: 'daily' }
const obj = { metadata: { namespace: ref.namespace, name: ref.name } }
function session(user: string, scaleWorkload = vi.fn()) {
  setSession({ role: 'operator', impersonation: { user, groups: [] } })
  dataMode.cluster = { id: 1, name: 'test', environment: '', readOnly: false }
  const allowed = (q: AccessCheck) =>
    (q.resource === 'jobs' && q.group === 'batch' && q.verb === 'create' && q.namespace === 'shop' && !q.name) ||
    (q.resource === 'persistentvolumeclaims' && (q.verb !== 'patch' || q.name !== 'data' || q.namespace !== 'shop')) ||
    (q.resource === 'applications' && q.group === 'argoproj.io' && q.verb === 'delete') ||
    (['statefulsets', 'deployments'].includes(q.resource) && q.group === 'apps' && q.subresource === 'scale' &&
      (q.verb === 'patch' || (q.verb === 'get' && user !== 'patch-only'))) ||
    (q.resource === 'nodes' && ['patch', 'get'].includes(q.verb)) ||
    (q.resource === 'pods' && q.subresource !== 'eviction' && q.namespace !== 'other')
  return fakeProviders({
    workloadOps: { scaleWorkload },
    cluster: {
      reviewAccess: async (checks) => ({ enforced: true, results: checks.map((q) => ({ allowed: allowed(q) })) }),
    },
  })
}

it('checks scale and job creation independently of patching the parent workload', async () => {
  await act(async () => {
    render(<DataContext.Provider value={session('operator')}>
      <ObjectOpsActions kind="CronJob" obj={obj} />
      <ObjectOpsActions kind="StatefulSet" obj={obj} />
    </DataContext.Provider>)
  })
  expect(screen.getByText('Trigger now').closest('button')?.disabled).toBe(false)
  expect(screen.getByText('Suspend').closest('button')?.disabled).toBe(true)
  expect(screen.getByText('Scale…').closest('button')?.disabled).toBe(false)
  expect(screen.getByText('Restart').closest('button')?.disabled).toBe(true)
})

it('updates the open row menu with the denied action and reason', async () => {
  const providers = session('menu')
  render(<DataContext.Provider value={providers}>
    <button onContextMenu={(e) => genericMenu(e, ref, providers, obj)}>Row</button>
    <ContextMenuHost />
  </DataContext.Provider>)
  await act(async () => { fireEvent.contextMenu(screen.getByText('Row')) })
  expect(screen.getByText('Trigger now').closest('button')?.disabled).toBe(false)
  expect(screen.getByText('Suspend').closest('button')?.title).toContain('cronjobs.batch')
  fireEvent.keyDown(window, { key: 'Escape' })
})

it('leaves actions the role rules out of the row menu', async () => {
  const providers = session('reader')
  setSession({ role: 'viewer', impersonation: { user: 'reader', groups: [] } })
  render(<DataContext.Provider value={providers}>
    <button onContextMenu={(e) => genericMenu(e, ref, providers, obj)}>Row</button>
    <ContextMenuHost />
  </DataContext.Provider>)
  await act(async () => { fireEvent.contextMenu(screen.getByText('Row')) })
  const menu = await screen.findByRole('menu')
  within(menu).getByRole('menuitem', { name: 'Copy name' })
  expect(within(menu).queryByText('Trigger now')).toBeNull()
  expect(within(menu).queryByText('Delete…')).toBeNull()
  fireEvent.keyDown(window, { key: 'Escape' })
})

it('requires eviction in addition to cordon for drain', async () => {
  await act(async () => {
    render(<DataContext.Provider value={session('node')}>
      <NodeOpsActions node={{ name: 'worker' } as K8sNode} />
    </DataContext.Provider>)
  })
  expect(screen.getByText('Cordon').closest('button')?.disabled).toBe(false)
  expect(screen.getByText('Drain…').closest('button')?.title).toContain('pods/eviction')
})

it('blocks bulk delete when the second namespace is denied', async () => {
  const rows = ['shop', 'other'].map((namespace) => ({ namespace, name: 'web' } as Pod))
  const selection = { selected: new Set(['shop/web', 'other/web']), clear: vi.fn(), table: undefined }
  await act(async () => {
    render(<DataContext.Provider value={session('bulk')}>
      <ListOpsActions resource="Pods" rows={rows} selection={selection} />
    </DataContext.Provider>)
  })
  const button = screen.getByText('Delete (2)').closest('button')
  expect(button?.disabled).toBe(true)
  expect(button?.title).toContain('other')
})

it('uses the scale subresource for a Deployment without parent patch access', async () => {
  const scale = vi.fn().mockResolvedValue(undefined)
  const deployment = { namespace: 'shop', name: 'api', labels: {}, replicas: 1 } as Deployment
  await act(async () => {
    render(<DataContext.Provider value={session('scaler', scale)}>
      <DeploymentDetail deployment={deployment} onDeleted={vi.fn()} />
    </DataContext.Provider>)
  })
  await act(async () => { fireEvent.click(screen.getByTitle('Scale up')) })
  expect(scale).toHaveBeenCalledWith('Deployment', 'shop', 'api', 2, undefined, 1)
  expect(screen.getByText('Restart').closest('button')?.disabled).toBe(true)
})

it('a one-step scale also needs to read the scale subresource; Scale… only to patch it', async () => {
  const scale = vi.fn().mockResolvedValue(undefined)
  const deployment = { namespace: 'shop', name: 'api', labels: {}, replicas: 1 } as Deployment
  const providers = session('patch-only', scale)
  await act(async () => {
    render(<DataContext.Provider value={providers}>
      <DeploymentDetail deployment={deployment} onDeleted={vi.fn()} />
      <button onContextMenu={(e) => deploymentMenu(e, deployment, providers)}>Row</button>
      <ContextMenuHost />
    </DataContext.Provider>)
  })
  // The detail toolbar's + (its title is the reason once refused).
  const up = document.querySelector<HTMLButtonElement>('.detail__scale button:last-child')
  await waitFor(() => expect(up?.disabled).toBe(true))
  expect(up?.title).toContain('deployments/scale')
  await act(async () => { fireEvent.contextMenu(screen.getByText('Row')) })
  const menu = await screen.findByRole('menu')
  const quick = within(menu).getByRole('menuitem', { name: 'Scale up (1 → 2)' })
  await waitFor(() => expect((quick as HTMLButtonElement).disabled).toBe(true))
  expect(quick.title).toContain('get')
  expect(quick.title).toContain('deployments/scale')
  const dialog = within(menu).getByRole('menuitem', { name: 'Scale…' }) as HTMLButtonElement
  expect(dialog.disabled).toBe(false)
  fireEvent.keyDown(window, { key: 'Escape' })
})

it('checks PVC expansion on the named claim', async () => {
  vi.spyOn(storageData(), 'listPvcs').mockResolvedValue([
    { namespace: 'shop', name: 'data', accessModes: [] } as unknown as PvcSummary,
  ])
  render(<DataContext.Provider value={session('storage')}><PvcListPage /></DataContext.Provider>)
  await waitFor(() => expect(screen.getByText('Expand').closest('button')?.title).toContain('persistentvolumeclaims'))
})

it('separates Argo CD deletion from operations that patch the Application', async () => {
  const providers = session('applications')
  const [{ name, namespace }] = await argoCd().listApplications()
  render(<DataContext.Provider value={providers}>
    <ApplicationDetailPage tab={{ kind: 'application', id: name, title: name, props: { name, namespace } }} />
  </DataContext.Provider>)
  const refresh = await screen.findByRole('button', { name: 'Refresh' })
  expect(refresh.title).toContain('applications.argoproj.io')
  expect(screen.getByRole('button', { name: 'Sync' }).hasAttribute('disabled')).toBe(true)
  expect(screen.getByRole('button', { name: 'Delete' }).hasAttribute('disabled')).toBe(false)
})
