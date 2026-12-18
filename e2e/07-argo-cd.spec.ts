import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { create, installCrd, LABEL, loadState } from './lib/fixtures.ts'
import { clusterHeaders } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { primaryAdmin, shot } from './lib/ui.ts'

test('argo-cd: selective sync requires a current selection and writes exactly that resource', async ({ browser }) => {
  test.setTimeout(150_000)
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const namespace = s.nsA
  const name = s.run + '-app'
  const apiVersion = 'argoproj.io/v1alpha1'
  const crd = installCrd(s, k, 'Application', apiVersion)
  const chosen = { group: 'apps', kind: 'Deployment', namespace, name: s.deployment }
  const other = { group: '', kind: 'Service', namespace, name: s.run + '-service' }
  const resources = [chosen, other]
  create(s, k, [{
    apiVersion, kind: 'Application', metadata: { namespace, name, labels: { [LABEL]: s.run } },
    spec: { project: 'default', source: { targetRevision: 'HEAD' } }, status: { resources },
  }])
  const target = [crd, name, '-n', namespace]
  const read = () => k.json<{ status: { resources: typeof resources }; operation?: { sync: { resources: unknown[] } } }>(
    ['get', ...target], { as: 'kubebench:admin' })
  expect(read().status.resources).toEqual(resources)
  expect(read()).not.toHaveProperty('operation')

  const { context, page } = await primaryAdmin(browser, s)
  try {
    // Detection may still have a negative result from before the CRD existed.
    await expect.poll(async () => {
      const { plugins } = await (await page.request.get('/api/plugins')).json()
      return plugins.find((p: { id: string }) => p.id === 'argocd')?.status.available
    }, { timeout: 75_000, intervals: [2000] }).toBe(true)
    await page.reload()
    const path = `/api/plugins/argocd/applications/${namespace}/${name}/sync`
    const refused = await page.request.post(path, { headers: clusterHeaders(s.clusterId), data: { resources: [] } })
    expect(refused.status()).toBe(400)
    expect(await refused.json()).toMatchObject({ reason: 'argocd.empty_resources' })
    expect(read()).not.toHaveProperty('operation')

    await page.getByTitle('Argo CD', { exact: true }).click()
    await page.locator('.kb-tree__label').filter({ hasText: name }).click()
    const dialog = page.getByRole('dialog')
    const send = dialog.getByRole('button', { name: 'Sync', exact: true })
    const pick = async () => {
      await page.getByRole('button', { name: 'Sync', exact: true }).click()
      await dialog.getByRole('checkbox', { name: /Sync only selected resources/ }).check()
      const service = dialog.getByRole('checkbox', { name: /Service / })
      await expect(service).toBeChecked()
      await service.uncheck()
      await expect(dialog.getByRole('checkbox', { name: /Deployment / })).toBeChecked()
      await expect(send).toBeEnabled()
    }
    await pick()
    const synced = page.waitForResponse(r => new URL(r.url()).pathname === path)
    await send.click()
    expect((await synced).ok()).toBe(true)
    await expect(dialog).toHaveCount(0)
    expect(read().operation?.sync.resources).toEqual([chosen])

    // No controller runs here. Clear the completed request, then withdraw the selection.
    const uid = s.created.find(f => f.kind === 'Application' && f.name === name)!.uid
    const patch = (change: object) => k.run(['patch', ...target, '--type=merge', '-p', JSON.stringify({ metadata: { uid }, ...change })])
    patch({ operation: null })
    expect(read()).not.toHaveProperty('operation')
    await pick()
    patch({ status: { resources: [other] } })
    expect(read().status.resources).toEqual([other])
    await expect(dialog.getByText('Select at least one resource.')).toBeVisible({ timeout: 30_000 })
    await expect(dialog.getByRole('checkbox', { name: /Deployment / })).toHaveCount(0)
    await expect(send).toBeDisabled()
    expect(read()).not.toHaveProperty('operation')
    await shot(page, '07-argo-cd')
  } finally {
    await context.close()
  }
})
