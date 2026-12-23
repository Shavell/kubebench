import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { loadState } from './lib/fixtures.ts'
import { Kubectl } from './lib/kubectl.ts'
import { pickAccount, session, shot } from './lib/ui.ts'

test('sign-in: a real user reaches the workbench as their own Kubernetes identity', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const { context, page } = await session(browser, s.alice)
  try {
    // The workbench shows the signed-in user and the identity the cluster sees.
    await expect(page.getByText(`As ${s.alice.k8sUser}`)).toBeVisible()
    await expect(page.getByText(s.alice.username, { exact: true }).last()).toBeVisible()
    await expect(page.getByText('Demo data')).toHaveCount(0)
    await shot(page, '01-signin')

    // The server agrees: this session is the live cluster, not the demo.
    const info = await (await page.request.get('/api/info')).json()
    expect(info.user).toBe(s.alice.username)
    expect(info.role).toBe('user')
    expect(info.cluster.name).toBe(s.clusterName)
    expect(info.permissions.canWrite).toBe(false)

    // kubectl, same identity: alice has her namespace and only it.
    expect(k.run(['auth', 'whoami', '-o', 'jsonpath={.status.userInfo.username}'], { as: s.alice.k8sUser })).toBe(s.alice.k8sUser)
    expect(k.run(['auth', 'can-i', 'list', 'pods', '-n', s.nsA], { as: s.alice.k8sUser }).trim()).toBe('yes')
    expect(k.try(['auth', 'can-i', 'list', 'pods', '-n', s.nsB], { as: s.alice.k8sUser }).stdout.trim()).toBe('no')
  } finally {
    await context.close()
  }
})

test('sign-in: a wrong password does not reach the workbench', async ({ page }) => {
  const s = loadState()
  await page.goto('/')
  await pickAccount(page)
  await page.getByLabel('Username').fill(s.alice.username)
  await page.getByLabel('Password').fill('not-the-password')
  await page.getByRole('button', { name: 'Sign In', exact: true }).click()
  await expect(page.getByText('Invalid username or password')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Toggle Panel' })).toHaveCount(0)
})
