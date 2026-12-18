import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { loadState } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { openWorkload, selectNamespace, session, shot } from './lib/ui.ts'

test('pod list: the names and namespaces on screen are the ones kubectl lists for the same user', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  // The fixture Deployment is ready before the check, with a time limit and no fixed sleep.
  await expect.poll(() => k.try(['get', 'deployment', s.deployment, '-n', s.nsA, '-o', 'jsonpath={.status.readyReplicas}']).stdout, { timeout: 60_000 }).toBe('1')
  const { context, page } = await session(browser, s.alice)
  try {
    await selectNamespace(page, s.nsA)
    await openWorkload(page, 'Pods')
    const rows = page.locator('tbody tr')
    const expected = k.podNames(s.nsA, s.alice.k8sUser)
    expect(expected.length).toBeGreaterThan(0)
    await expect(rows).toHaveCount(expected.length)
    const names = (await rows.locator('td:nth-child(1)').allInnerTexts()).map((t) => t.trim()).sort()
    const namespaces = [...new Set((await rows.locator('td:nth-child(2)').allInnerTexts()).map((t) => t.trim()))]
    expect(names).toEqual(expected)
    expect(namespaces).toEqual([s.nsA])
    await shot(page, '02-pods')
  } finally {
    await context.close()
  }
})
