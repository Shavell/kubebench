import { expect, test, type Page } from '@playwright/test'
import { baseURL, idp, kubeconfig } from './lib/env.ts'
import { create, LABEL, loadState, type State } from './lib/fixtures.ts'
import { KubeBench, type ClusterEntry } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { fillSecret, shot, signIn } from './lib/ui.ts'

// Runs only with E2E_IDP=1: scripts/e2e-k3d.sh then deploys an OIDC provider
// and an LDAP directory into the first cluster and starts KubeBench with
// both. These names are the ones it seeds.
const OIDC = { name: 'Test SSO', username: 'idp-ann', group: 'kubebench-e2e-operators', role: 'operator' }
const LDAP = { name: 'Test directory', username: 'idp-ben', group: 'kubebench-e2e-viewers', role: 'viewer' }
/** Both users are also in a provider group named like KubeBench's admin role group. */
const RESERVED = 'kubebench:role:admin'
const SKIP = 'E2E_IDP=1 is not set: no identity-provider fixtures (scripts/e2e-k3d.sh deploys them with E2E_IDP=1)'

type Provider = typeof OIDC & { source: 'oidc' | 'ldap' }

/**
 * Prepares one provider's scenario and undoes it afterwards: impersonation
 * with a run prefix for external users and the role group on, the mapping of
 * the provider group, and RBAC that grants list pods in namespace A to the
 * provider group and in namespace B only to the reserved group.
 */
async function withProvider(p: Provider, body: (s: State, identity: string) => Promise<void>): Promise<void> {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const admin = await KubeBench.open(baseURL())
  await admin.login('admin', s.adminPassword)
  const methods = await admin.send<{ providers: { source: string; name: string }[] }>('GET', '/api/auth/methods')
  if (!methods.providers.some((m) => m.source === p.source && m.name === p.name)) {
    throw new Error(`KubeBench was not started with the ${p.source} fixture "${p.name}" (see scripts/e2e-k3d.sh)`)
  }
  const cluster = (await admin.send<ClusterEntry[]>('GET', '/api/clusters')).find((c) => c.id === s.clusterId)!
  const original = cluster.impersonation ?? {}
  const prefix = `${s.run}-${p.source}:`
  let mapping = 0
  try {
    await admin.send('PATCH', `/api/clusters/${s.clusterId}`, {
      impersonation: { enabled: true, userPrefix: 'kubebench:', externalUserPrefix: prefix, groupPrefix: '', roleGroup: true },
    })
    mapping = (await admin.send<{ id: number }>('POST', '/api/settings/auth/mappings', {
      group: p.group, source: p.source, role: p.role, cluster: s.clusterName,
    })).id
    const rbac = (name: string, namespace: string, group: string) => {
      const metadata = { name: `${s.run}-${name}`, namespace, labels: { [LABEL]: s.run } }
      const apiGroup = 'rbac.authorization.k8s.io'
      create(s, k, [
        { apiVersion: `${apiGroup}/v1`, kind: 'Role', metadata, rules: [{ apiGroups: [''], resources: ['pods'], verbs: ['get', 'list'] }] },
        { apiVersion: `${apiGroup}/v1`, kind: 'RoleBinding', metadata, roleRef: { apiGroup, kind: 'Role', name: metadata.name }, subjects: [{ apiGroup, kind: 'Group', name: group }] },
      ])
    }
    rbac(`${p.source}-group`, s.nsA, p.group)
    rbac(`${p.source}-reserved`, s.nsB, RESERVED)
    await body(s, prefix + p.username)
  } finally {
    try {
      if (mapping) await admin.send('DELETE', `/api/settings/auth/mappings/${mapping}`)
      // The first sign-in created the user; remove it with the run.
      const users = await admin.send<{ id: number; username: string; source?: string }[]>('GET', '/api/users')
      for (const u of users.filter((u) => u.username === p.username && u.source === p.source)) {
        await admin.send('DELETE', `/api/users/${u.id}`)
      }
      await admin.send('PATCH', `/api/clusters/${s.clusterId}`, { impersonation: original })
    } finally {
      await admin.dispose()
    }
  }
}

/** What KubeBench and the cluster see for the signed-in provider user. */
async function checkIdentity(page: Page, s: State, p: Provider, identity: string): Promise<void> {
  const k = new Kubectl(kubeconfig())
  // Dismiss "What's new" for the new user before looking at the workbench.
  const { version } = await (await page.request.get('/api/version')).json()
  expect((await page.request.patch('/api/auth/me', { data: { lastSeenVersion: version } })).ok()).toBe(true)
  await page.reload()
  await expect(page.getByText(`As ${identity}`)).toBeVisible()

  // KubeBench: the mapped role on the cluster, never the admin role.
  const info = await (await page.request.get('/api/info')).json()
  expect(info.user).toBe(p.username)
  expect(info.role).toBe('user')
  expect(info.cluster.name).toBe(s.clusterName)
  expect(info.permissions.canWrite).toBe(p.role === 'operator')
  // The provider group is sent, the reserved one is not; the role group is KubeBench's own.
  expect(info.impersonation).toMatchObject({ user: identity, groups: [p.group, `kubebench:role:${p.role}`] })
  expect((await page.request.get('/api/users')).status()).toBe(403)

  // The cluster: it answers for the impersonated identity, which lists pods
  // where the provider group may, and not where only the reserved group may.
  const review = await page.request.post('/api/access/review', {
    data: { checks: [{ verb: 'list', resource: 'pods', namespace: s.nsA }, { verb: 'list', resource: 'pods', namespace: s.nsB }] },
  })
  expect(await review.json()).toMatchObject({ enforced: true, user: identity, results: [{ allowed: true }, { allowed: false }] })
  const pods = await page.request.get(`/api/pods?ns=${s.nsA}`)
  expect(pods.ok()).toBe(true)
  expect(JSON.stringify(await pods.json())).toContain(s.deployment)
  expect((await page.request.get(`/api/pods?ns=${s.nsB}`)).status()).toBe(403)
  // The RBAC itself would grant it to a caller that really is in the reserved group.
  expect(k.run(['auth', 'can-i', 'list', 'pods', '-n', s.nsB, '--as-group', RESERVED], { as: identity }).trim()).toBe('yes')
}

test('identity providers: an OIDC user gets the role of their mapped group and the cluster sees their provider identity', async ({ browser }) => {
  const fixtures = idp()
  test.skip(!fixtures, SKIP)
  const p: Provider = { ...OIDC, source: 'oidc' }
  await withProvider(p, async (s, identity) => {
    const context = await browser.newContext({ baseURL: baseURL(), viewport: { width: 1440, height: 900 } })
    try {
      const page = await context.newPage()
      await page.goto('/')
      await page.getByRole('button', { name: `Sign in with ${p.name}` }).click()
      // The provider's own sign-in page.
      await page.locator('#username').fill(p.username)
      await fillSecret(page.locator('#password'), fixtures!.password)
      await page.locator('#kc-login').click()
      await expect(page.getByRole('button', { name: 'Toggle Panel' })).toBeVisible()
      await checkIdentity(page, s, p, identity)
      await shot(page, '13-identity-oidc')
    } finally {
      await context.close()
    }
  })
})

test('identity providers: a directory user gets the role of their mapped group; a provider group named like a role group grants nothing', async ({ browser }) => {
  const fixtures = idp()
  test.skip(!fixtures, SKIP)
  const p: Provider = { ...LDAP, source: 'ldap' }
  await withProvider(p, async (s, identity) => {
    const context = await browser.newContext({ baseURL: baseURL(), viewport: { width: 1440, height: 900 } })
    try {
      const page = await context.newPage()
      await signIn(page, { username: p.username, password: fixtures!.password }, p.name)
      await checkIdentity(page, s, p, identity)
      await shot(page, '13-identity-ldap')
    } finally {
      await context.close()
    }
  })
})
