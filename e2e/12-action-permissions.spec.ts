import { expect, test, type Page } from '@playwright/test'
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
    { apiGroups: ['apps'], resources: ['deployments/scale'], verbs: ['patch'] },
  ], s.nsA)
  const may = (...args: string[]) => k.try(['auth', 'can-i', ...args, '-n', s.nsA], { as }).ok
  await expect.poll(() => may('patch', 'deployments.apps', '--subresource=scale')).toBe(true)
  expect(may('patch', 'deployments.apps')).toBe(false)
  expect(may('get', 'deployments.apps', '--subresource=scale')).toBe(false)
  const before = k.replicas(s.nsA, s.deployment)
  const scaleResponse = (page: Page) =>
    page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/scale') && r.request().method() === 'POST')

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
    // A one-step scale sends the count shown, which the server reads first: patch alone is not enough.
    const quick = menu.getByRole('menuitem', { name: `Scale up (${before} → ${before + 1})` })
    await expect(quick).toBeDisabled()
    await expect(quick).toHaveAttribute('title', /deployments\/scale/)
    await shot(page, '12-action-permissions')

    // Scale… needs only patch on the scale subresource.
    await menu.getByRole('menuitem', { name: 'Scale…' }).click()
    const dialog = page.getByRole('dialog', { name: `Scale Deployment ${s.deployment}` })
    await dialog.getByRole('spinbutton').fill(String(before + 1))
    const scaled = scaleResponse(page)
    await dialog.getByRole('button', { name: 'Scale', exact: true }).click()
    expect((await scaled).ok()).toBe(true)
    await expect.poll(() => k.replicas(s.nsA, s.deployment), { timeout: 30_000 }).toBe(before + 1)
    // The live update reaches the impersonated user's open list.
    await expect(row).toContainText(`${before + 1}/${before + 1}`, { timeout: 30_000 })

    // With get on the scale subresource too, a one-step scale (the count shown sent along) goes
    // through. Sent directly: the UI's access answers are cached for a minute, and the
    // one-step menu path itself is covered by the two-tabs scenario.
    grant(s, k, s.operator, 'scale-reader', [
      { apiGroups: ['apps'], resources: ['deployments/scale'], verbs: ['get'] },
    ], s.nsA)
    await expect.poll(() => may('get', 'deployments.apps', '--subresource=scale')).toBe(true)
    const stepped = await page.request.post(
      `/api/workloads/scale?kind=Deployment&ns=${s.nsA}&name=${s.deployment}&replicas=${before + 2}&expectedReplicas=${before + 1}`,
      { headers: clusterHeaders(s.clusterId) },
    )
    expect(stepped.ok()).toBe(true)
    await expect.poll(() => k.replicas(s.nsA, s.deployment), { timeout: 30_000 }).toBe(before + 2)
    await expect(row).toContainText(`${before + 2}/${before + 2}`, { timeout: 30_000 })

    // A scale made from a count that is no longer current is refused and changes nothing.
    const stale = await page.request.post(
      `/api/workloads/scale?kind=Deployment&ns=${s.nsA}&name=${s.deployment}&replicas=${before}&expectedReplicas=${before}`,
      { headers: clusterHeaders(s.clusterId) },
    )
    expect(stale.status()).toBe(409)
    expect(await stale.json()).toMatchObject({ code: 'conflict', reason: 'workload.scale_changed' })
    expect(k.replicas(s.nsA, s.deployment)).toBe(before + 2)
  } finally {
    await context.close()
    k.run(['scale', 'deployment', s.deployment, '-n', s.nsA, `--replicas=${before}`])
  }
})
