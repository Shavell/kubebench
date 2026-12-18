import { expect, test, type Browser } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { loadState, type Person } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { openWorkload, selectNamespace, session, shot } from './lib/ui.ts'

async function denied(browser: Browser, who: Person, own: string, other: string, name: string): Promise<void> {
  const k = new Kubectl(kubeconfig())
  const otherPods = k.podNames(other) // the admin's view: what must not leak
  expect(otherPods.length).toBeGreaterThan(0)
  const { context, page } = await session(browser, who)
  try {
    await selectNamespace(page, own)
    await openWorkload(page, 'Pods')
    await expect(page.locator('tbody tr')).toHaveCount(k.podNames(own, who.k8sUser).length)

    const refused = page.waitForResponse((r) => r.url().includes('/api/pods') && r.url().includes(`ns=${other}`))
    await selectNamespace(page, other)
    expect((await refused).status()).toBe(403)
    await expect(page.getByText('No permission', { exact: true })).toBeVisible()
    await expect(page.getByText(`no permission to list pods in namespace "${other}"`)).toBeVisible()
    for (const p of otherPods) await expect(page.getByText(p)).toHaveCount(0)
    await expect(page.locator('tbody tr')).toHaveCount(0)
    await shot(page, name)

    // kubectl as the same identity: refused, and nothing of the other namespace comes back.
    const r = k.try(['get', 'pods', '-n', other], { as: who.k8sUser })
    expect(r.ok).toBe(false)
    expect(r.stderr).toContain('forbidden')
    expect(r.stdout).not.toContain(otherPods[0])
  } finally {
    await context.close()
  }
}

test('isolation: alice cannot see the namespace of bob', async ({ browser }) => {
  const s = loadState()
  await denied(browser, s.alice, s.nsA, s.nsB, '03-isolation-alice')
})

test('isolation: bob cannot see the namespace of alice', async ({ browser }) => {
  const s = loadState()
  await denied(browser, s.bob, s.nsB, s.nsA, '03-isolation-bob')
})
