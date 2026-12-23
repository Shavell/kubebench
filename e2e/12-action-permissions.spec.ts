import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { grant, loadState } from './lib/fixtures.ts'
import { clusterHeaders } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { openWorkload, selectNamespace, session, shot } from './lib/ui.ts'

test('action permissions: who may only scale can scale and cannot restart or delete', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const as = s.operator.k8sUser
  grant(s, k, s.operator, 'scaler', [
    { apiGroups: ['apps'], resources: ['deployments'], verbs: ['get', 'list', 'watch'] },
    // get: a one-step scale reads the current count first, so a change made meanwhile is refused.
    { apiGroups: ['apps'], resources: ['deployments/scale'], verbs: ['get', 'patch'] },
  ], s.nsA)
  const may = (...args: string[]) => k.try(['auth', 'can-i', ...args, '-n', s.nsA], { as }).ok
  await expect.poll(() => may('patch', 'deployments.apps', '--subresource=scale')).toBe(true)
  expect(may('patch', 'deployments.apps')).toBe(false)
  const before = k.replicas(s.nsA, s.deployment)

  const { context, page } = await session(browser, s.operator)
  try {
    await selectNamespace(page, s.nsA)
    await openWorkload(page, 'Deployments')
    const row = page.getByRole('row', { name: new RegExp(s.deployment) })
    await row.click({ button: 'right' })
    const menu = page.getByRole('menu')
    const restart = menu.getByRole('menuitem', { name: 'Restart' })
    await expect(restart).toBeDisabled()
    await expect(restart).toHaveAttribute('title', /deployments\.apps/)
    await expect(menu.getByRole('menuitem', { name: 'Delete' })).toBeDisabled()
    await shot(page, '12-action-permissions')
    const scaled = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/scale') && r.request().method() === 'POST')
    await menu.getByRole('menuitem', { name: `Scale up (${before} → ${before + 1})` }).click()
    expect((await scaled).ok()).toBe(true)
    await expect.poll(() => k.replicas(s.nsA, s.deployment), { timeout: 30_000 }).toBe(before + 1)

    // The live update reaches the impersonated user's open list.
    await expect(row).toContainText(`${before + 1}/${before + 1}`, { timeout: 30_000 })

    // A scale made from a count that is no longer current is refused and changes nothing.
    const stale = await page.request.post(
      `/api/workloads/scale?kind=Deployment&ns=${s.nsA}&name=${s.deployment}&replicas=${before}&expectedReplicas=${before}`,
      { headers: clusterHeaders(s.clusterId) },
    )
    expect(stale.status()).toBe(409)
    expect(await stale.json()).toMatchObject({ code: 'conflict', reason: 'workload.scale_changed' })
    expect(k.replicas(s.nsA, s.deployment)).toBe(before + 1)
  } finally {
    await context.close()
    k.run(['scale', 'deployment', s.deployment, '-n', s.nsA, `--replicas=${before}`])
  }
})
