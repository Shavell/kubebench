import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { create, grant, installCrd, LABEL, loadState } from './lib/fixtures.ts'
import { clusterHeaders } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { session, shot } from './lib/ui.ts'

test('redaction: viewer lists, YAML and passthrough never expose cloud-init data', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const namespace = s.nsB
  const sentinel = 'FAKECLOUDINIT' + s.run
  const annotation = 'kubectl.kubernetes.io/last-applied-configuration'
  const vm = { spec: { template: { spec: { volumes: [{ name: 'seed', cloudInitNoCloud: { userData: sentinel } }] } } } }
  const field = '.spec.template.spec.volumes[0].cloudInitNoCloud.userData'
  const objects = [
    { kind: 'VirtualMachine', apiVersion: 'kubevirt.io/v1', field, body: vm },
    { kind: 'VirtualMachineSnapshotContent', apiVersion: 'snapshot.kubevirt.io/v1beta1',
      field: '.spec.source.virtualMachine' + field, body: { spec: { source: { virtualMachine: vm } } } },
    { kind: 'ControllerRevision', apiVersion: 'apps/v1', field: '.data' + field, body: { revision: 1, data: vm } },
  ].map(o => {
    const name = s.run + '-' + o.kind.toLowerCase()
    const resource = o.kind === 'ControllerRevision' ? 'controllerrevisions.apps' : installCrd(s, k, o.kind, o.apiVersion, o.field)
    const metadata = { name, namespace, labels: { [LABEL]: s.run }, annotations: { [annotation]: JSON.stringify(o.body) } }
    create(s, k, [{ apiVersion: o.apiVersion, kind: o.kind, metadata, ...o.body }])
    return { ...o, resource, name }
  })
  grant(s, k, s.bob, 'redaction', [
    ...objects.map(o => ({ apiGroups: [o.apiVersion.split('/')[0]], resources: [o.resource.split('.')[0]], verbs: ['get', 'list'] })),
  ])
  for (const { resource, name, field } of objects) {
    const args = ['get', resource, name, '-n', namespace]
    const as = s.bob.k8sUser
    expect(k.run([...args, '-o', 'jsonpath={' + field + '}'], { as })).toBe(sentinel)
    const stored = k.json<{ metadata: { annotations: Record<string, string> } }>(args, { as })
    expect(stored.metadata.annotations[annotation]).toContain(sentinel)
    expect(stored.metadata).not.toHaveProperty('ownerReferences')
  }

  const { context, page } = await session(browser, s.bob)
  try {
    const bodies: Promise<string | null>[] = []
    page.on('response', response => {
      const path = new URL(response.url()).pathname
      if (path.startsWith('/api/') && response.headers()['content-type']?.includes('application/json')) {
        bodies.push(response.text().catch(() => null))
      }
    })
    const headers = clusterHeaders(s.clusterId)
    const get = async (path: string, status = 200) => {
      const response = await page.request.get(path, { headers })
      expect(response.status()).toBe(status)
      const result = await response.json()
      expect(JSON.stringify(result)).not.toContain(sentinel)
      return result
    }
    expect((await get('/api/info')).permissions.role).toBe('viewer')
    await page.getByTitle('Custom Resources (CRDs)', { exact: true }).click()
    for (const { kind, name, apiVersion, resource } of objects) {
      const raw = `/api/k8s/apis/${apiVersion}/namespaces/${namespace}/${resource.split('.')[0]}`
      for (const path of [raw, raw + '/' + name]) {
        expect(await get(path, 403)).toMatchObject({ reason: 'passthrough.credentials' })
      }
      const { yaml } = await get('/api/yaml?' + new URLSearchParams({ apiVersion, kind, ns: namespace, name }))
      expect(yaml).toContain(name)
      expect(yaml).toContain(annotation)
      expect(yaml).toMatch(kind === 'ControllerRevision' ? /data: .*redacted/ : /userData: .*redacted/)
      if (kind === 'ControllerRevision') continue

      const rows = await get('/api/crds/instances?crd=' + resource)
      expect(rows).toContainEqual(expect.objectContaining({ name, namespace, extra: { CloudData: expect.stringContaining('redacted') } }))
      await page.getByText('All Definitions', { exact: true }).first().click()
      const list = page.waitForResponse(r => new URL(r.url()).searchParams.get('crd') === resource)
      await page.getByRole('row').filter({ hasText: resource }).click()
      expect((await list).ok()).toBe(true)
      const row = page.getByRole('row').filter({ hasText: name })
      await expect(row).toContainText('redacted')
      await expect(page.locator('body')).not.toContainText(sentinel)
      const document = page.waitForResponse(r => r.url().includes('/api/yaml?') && new URL(r.url()).searchParams.get('name') === name)
      await row.click()
      const response = await document
      expect(response.ok()).toBe(true)
      expect((await response.json()).yaml).toContain(name)
      await expect(page.locator('.view-lines:visible').filter({ hasText: name }).first()).toContainText('redacted')
      await expect(page.locator('body')).not.toContainText(sentinel)
      await shot(page, '10-' + kind)
    }
    for (const body of await Promise.all(bodies)) {
      expect(body).not.toBeNull()
      expect(body).not.toContain(sentinel)
    }
  } finally {
    await context.close()
  }
})
