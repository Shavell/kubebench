import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { loadState } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { openWorkload, shot } from './lib/ui.ts'

/**
 * Kind, namespace, name and (for Deployments) replicas and generation of what the cluster holds,
 * without kube-system, where the cluster's own add-ons come and go while it settles, and without
 * the cluster-scoped objects of the add-ons installed into kube-system by Helm (k3s Traefik's roles).
 */
function inventory(k: Kubectl): string {
  const l = k.json<{ items: { kind: string; metadata: { namespace?: string; name: string; generation?: number; annotations?: Record<string, string> }; spec?: { replicas?: number } }[] }>([
    'get',
    'namespaces,deployments,services,configmaps,serviceaccounts,clusterroles,clusterrolebindings',
    '-A',
  ])
  return l.items
    .filter((i) => i.metadata.namespace !== 'kube-system' && !i.metadata.name.startsWith('kube-system'))
    .filter((i) => i.metadata.annotations?.['meta.helm.sh/release-namespace'] !== 'kube-system')
    .map((i) => `${i.kind} ${i.metadata.namespace ?? '-'}/${i.metadata.name} ${i.spec?.replicas ?? ''}/${i.metadata.generation ?? ''}`)
    .sort()
    .join('\n')
}

test('demo: ?demo opens the sample workbench and leaves the real cluster alone', async ({ page }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const before = inventory(k)
  const api: string[] = []
  page.on('request', (r) => {
    if (new URL(r.url()).pathname.startsWith('/api/')) api.push(`${r.method()} ${new URL(r.url()).pathname}`)
  })
  await page.goto('/?demo')
  await expect(page.getByText('Demo data')).toBeVisible()
  await expect(page.getByText('kind-dev-cluster')).toBeVisible()
  await openWorkload(page, 'Pods')
  await expect(page.getByRole('cell', { name: 'etcd-kb-control-plane', exact: true })).toBeVisible()
  // Sample data, not the cluster's: none of the fixtures is listed, and no API was called.
  await expect(page.getByText(s.nsA)).toHaveCount(0)
  await expect(page.getByText(s.clusterName)).toHaveCount(0)
  expect(api).toEqual([])
  await shot(page, '05-demo')
  expect(inventory(k)).toBe(before)
})
