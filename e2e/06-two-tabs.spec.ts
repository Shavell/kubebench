import { expect, test, type Page } from '@playwright/test'
import { kubeconfig, kubeconfig2 } from './lib/env.ts'
import { loadState } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { openWorkload, selectNamespace, session, shot } from './lib/ui.ts'

/** The status bar item naming the active cluster. */
const clusterItem = (page: Page, name: string) => page.locator('button[aria-haspopup="menu"]').filter({ hasText: name })

test('two tabs: a scale made in a tab that shows cluster A must not change cluster B', async ({ browser }) => {
  // Only a run declared single-cluster may skip it; scripts/e2e.sh and summary.mjs fail any other.
  test.skip(!kubeconfig2() && process.env.E2E_SINGLE_CLUSTER === '1', 'E2E_SINGLE_CLUSTER=1: no second cluster (KUBECONFIG2), this run is not a full pass')
  if (!kubeconfig2()) throw new Error('KUBECONFIG2 (a second disposable cluster) is required; set E2E_SINGLE_CLUSTER=1 to skip this scenario')
  const s = loadState()
  const second = s.second!
  const a = new Kubectl(kubeconfig())
  const b = new Kubectl(kubeconfig2()!)
  const { context, page: tab1 } = await session(browser, { username: 'admin', password: s.adminPassword })
  try {
    // Start on cluster A whatever an earlier session left active.
    await context.request.post(`/api/clusters/activate?id=${s.clusterId}`)
    await tab1.reload()

    // Tab 1 shows cluster A's Deployment.
    await selectNamespace(tab1, second.ns)
    await openWorkload(tab1, 'Deployments')
    await expect(tab1.getByRole('row', { name: new RegExp(second.deployment) })).toBeVisible()
    await expect(clusterItem(tab1, s.clusterName)).toBeVisible()

    // Tab 2 (same session) switches to cluster B.
    const tab2 = await context.newPage()
    await tab2.goto('/')
    await clusterItem(tab2, s.clusterName).click()
    await tab2.getByText(second.name, { exact: true }).click()
    await expect(clusterItem(tab2, second.name)).toBeVisible()
    await shot(tab2, '06-two-tabs-tab2')

    const scale = async () => {
      await tab1.getByRole('row', { name: new RegExp(second.deployment) }).click({ button: 'right' })
      const response = tab1.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/scale') && r.request().method() === 'POST')
      await tab1.getByText('Scale up (1 → 2)').click()
      return response
    }
    // The stale tab is told before anything is sent: by its next request on cluster A, either a
    // background permission check or the one the row menu makes. Whichever comes first, the notice
    // covers the page, so the right-click may not get through.
    const notice = tab1.getByRole('alertdialog')
    if (!(await notice.isVisible())) {
      await tab1.getByRole('row', { name: new RegExp(second.deployment) }).click({ button: 'right', timeout: 5_000 }).catch(() => {})
    }
    await expect(notice).toContainText(`The active cluster was changed in another window to ${second.name}.`)
    await expect(notice.getByRole('button', { name: 'Reload' })).toBeVisible()
    await expect(clusterItem(tab1, s.clusterName)).toBeVisible()
    expect(a.replicas(second.ns, second.deployment)).toBe(1)
    expect(b.replicas(second.ns, second.deployment)).toBe(1)
    await shot(tab1, '06-two-tabs-tab1')

    // The server refuses the write itself too, as a tab with fresh permission answers would send it.
    const refused = await context.request.post('/api/workloads/scale', {
      headers: { 'X-KubeBench-Cluster': String(s.clusterId) },
      data: { kind: 'Deployment', apiVersion: 'apps/v1', ns: second.ns, name: second.deployment, replicas: 2 },
    })
    expect(refused.status()).toBe(409)
    expect(await refused.json()).toMatchObject({ reason: 'cluster.changed' })
    expect(a.replicas(second.ns, second.deployment)).toBe(1)
    expect(b.replicas(second.ns, second.deployment)).toBe(1)

    await notice.getByRole('button', { name: 'Switch back' }).click()
    await expect(notice).toHaveCount(0)
    await expect(clusterItem(tab1, s.clusterName)).toBeVisible()
    await expect(tab1.getByTitle('Namespace filter')).toHaveText(second.ns)
    await openWorkload(tab1, 'Deployments')
    expect((await scale()).ok()).toBe(true)
    await expect.poll(() => a.replicas(second.ns, second.deployment), { timeout: 30_000 }).toBe(2)
    expect(b.replicas(second.ns, second.deployment)).toBe(1)
  } finally {
    await context.close()
  }
})
