import { expect, test } from '@playwright/test'
import { baseURL, kubeconfig } from './lib/env.ts'
import { create, LABEL, loadState } from './lib/fixtures.ts'
import { KubeBench } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { signIn } from './lib/ui.ts'

test('stream identity: changing a local role group ends an existing watch', async ({ page }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const admin = await KubeBench.open(baseURL())
  const settings = (roleGroup: boolean) => admin.send('PATCH', '/api/clusters/' + s.clusterId, {
    impersonation: { enabled: true, userPrefix: 'kubebench:', roleGroup },
  })
  try {
    await admin.login('admin', s.adminPassword)
    const users = await admin.send<{ id: number; username: string }[]>('GET', '/api/users')
    const id = users.find(u => u.username === s.alice.username)!.id
    expect(s.userIds).toContain(id)
    const assign = (role: string) => admin.send('PUT', `/api/users/${id}/clusters`, { assignments: [{ clusterId: s.clusterId, role }] })
    await settings(true)
    try {
      await signIn(page, s.alice)
      const identity = async (role: string) => {
        const group = 'kubebench:role:' + role
        const as = s.alice.k8sUser
        const info = await (await page.request.get('/api/info')).json()
        expect(info.impersonation).toMatchObject({ user: as, groups: [group] })
        const review = k.json(['auth', 'whoami', '--as-group', group], { as })
        expect(review).toMatchObject({ status: { userInfo: { username: as, groups: expect.arrayContaining([group]) } } })
      }
      await identity('viewer')
      // A dedicated stream cannot silently reconnect under the new identity.
      const events: { type: string }[] = []
      await page.exposeFunction('watchEvent', (event: { type: string }) => events.push(event))
      await page.evaluate(cluster => {
        const stream = new EventSource('/api/watch?topics=configmaps&cluster=' + cluster)
        const report = (window as Window & { watchEvent?: (event: object) => void }).watchEvent!
        for (const type of ['status', 'change', 'end']) {
          stream.addEventListener(type, event => {
            report({ type, ...JSON.parse((event as MessageEvent).data) })
            if (type === 'end') stream.close()
          })
        }
        stream.onerror = () => stream.close()
      }, s.clusterId)
      await expect.poll(() => events).toContainEqual(expect.objectContaining({ type: 'status', topic: 'configmaps', mode: 'live' }))
      const name = s.run + '-watch'
      const before = events.length
      create(s, k, [{ kind: 'ConfigMap', apiVersion: 'v1', metadata: { name, namespace: s.nsA, labels: { [LABEL]: s.run } } }])
      const config = k.json(['get', 'configmap', name, '-n', s.nsA, '--as-group', 'kubebench:role:viewer'], { as: s.alice.k8sUser })
      expect(config).toMatchObject({ metadata: { name, labels: { [LABEL]: s.run } } })
      await expect.poll(() => events.slice(before)).toContainEqual({ type: 'change', topic: 'configmaps', namespace: s.nsA })
      expect(events.some(e => e.type === 'end')).toBe(false)
      await assign('operator')
      await identity('operator')
      await expect.poll(() => events.find(e => e.type === 'end'), { timeout: 40_000 }).toMatchObject({
        reason: 'streams.closed', params: { cause: { reason: 'impersonation.changed' } },
      })
    } finally {
      await assign('viewer')
    }
  } finally {
    try {
      await settings(false)
    } finally {
      await admin.dispose()
    }
  }
})
