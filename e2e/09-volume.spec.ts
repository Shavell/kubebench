import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { create, grant, LABEL, loadState } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { selectNamespace, session, shot } from './lib/ui.ts'

test('volume: an operator can expand a bound claim without listing classes', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const namespace = s.nsA
  const name = s.run + '-claim'
  const volumeName = s.run + '-pv'
  const storageClassName = s.run + '-class'
  const labels = { [LABEL]: s.run }
  const accessModes = ['ReadWriteOnce']
  create(s, k, [
    {
      apiVersion: 'storage.k8s.io/v1', kind: 'StorageClass', metadata: { name: storageClassName, labels },
      provisioner: 'kubernetes.io/no-provisioner', allowVolumeExpansion: true,
    },
    {
      apiVersion: 'v1', kind: 'PersistentVolume', metadata: { name: volumeName, labels },
      spec: {
        storageClassName, accessModes, capacity: { storage: '1Gi' }, persistentVolumeReclaimPolicy: 'Retain',
        claimRef: { name, namespace }, csi: { driver: 'e2e.invalid', volumeHandle: volumeName },
      },
    },
    {
      apiVersion: 'v1', kind: 'PersistentVolumeClaim', metadata: { name, namespace, labels },
      spec: { storageClassName, accessModes, volumeName, resources: { requests: { storage: '1Gi' } } },
    },
  ])
  grant(s, k, s.operator, 'claims', [
    { apiGroups: [''], resources: ['persistentvolumeclaims'], verbs: ['get', 'list', 'watch', 'patch'] },
  ], namespace)
  grant(s, k, s.operator, 'classes', [
    { apiGroups: ['storage.k8s.io'], resources: ['storageclasses'], resourceNames: [storageClassName], verbs: ['get'] },
  ])
  const as = s.operator.k8sUser
  k.run(['wait', 'pvc/' + name, '-n', namespace, '--for=jsonpath={.status.phase}=Bound', '--timeout=30s'])
  const claim = () => k.json(['get', 'pvc', name, '-n', namespace], { as })
  expect(claim()).toMatchObject({ spec: { volumeName, storageClassName, resources: { requests: { storage: '1Gi' } } } })
  expect(k.json(['get', 'pv', volumeName])).toMatchObject({ status: { phase: 'Bound' }, spec: { claimRef: { name, namespace } } })
  expect(k.json(['get', 'storageclass', storageClassName], { as })).toMatchObject({ allowVolumeExpansion: true })
  expect(k.run(['auth', 'can-i', 'patch', 'pvc', '-n', namespace], { as }).trim()).toBe('yes')
  const list = k.try(['get', 'storageclasses'], { as })
  expect(list.ok).toBe(false)
  expect(list.stderr).toContain('forbidden')

  const { context, page } = await session(browser, s.operator)
  try {
    await expect(page.getByText('As ' + as)).toBeVisible()
    await selectNamespace(page, namespace)
    await page.getByTitle('Storage', { exact: true }).click()
    const loaded = page.waitForResponse(r => r.url().includes('/storage/pvcs?ns=' + namespace))
    await page.getByText('PersistentVolumeClaims', { exact: true }).first().click()
    expect((await loaded).ok()).toBe(true)
    await page.getByRole('row').filter({ hasText: name }).getByRole('button', { name: 'Expand' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('textbox').fill('2')
    const resized = page.waitForResponse(r => r.url().endsWith('/' + name + '/resize'))
    await dialog.getByRole('button', { name: 'Expand' }).click()
    expect((await resized).ok()).toBe(true)
    await expect(dialog).toHaveCount(0)
    await expect(page.getByText(name + ' is being expanded to 2Gi.')).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
    expect(claim()).toMatchObject({ spec: { resources: { requests: { storage: '2Gi' } } } })
    await shot(page, '09-volume')
  } finally {
    await context.close()
  }
})
