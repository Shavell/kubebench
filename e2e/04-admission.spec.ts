import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { loadState } from './lib/fixtures.ts'
import { clusterHeaders } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { session, shot } from './lib/ui.ts'

const POLICY_API = (name: string) => `/api/plugins/admission/policies/admissionregistration.k8s.io/validatingadmissionpolicies/${name}`

test('admission: a policy whose bindings the user may not list shows Unknown, never Unbound', async ({ browser }) => {
  const s = loadState()
  const admin = new Kubectl(kubeconfig())
  const carol = s.carol.k8sUser
  const { context, page } = await session(browser, s.carol)
  try {
    // Open the policy while carol may still list bindings: it is bound.
    await page.getByTitle('Admission policies').click()
    await page.getByText('Policies', { exact: true }).first().click()
    await page.getByRole('cell', { name: s.policy }).first().click()
    await expect(page.getByText('Ready', { exact: true })).toBeVisible()

    // Withdraw the permission to list bindings (a fixture RBAC object), keep reading the policy.
    const reader = s.created.find(f => f.kind === 'ClusterRoleBinding' && f.name === s.bindingReader && !f.second)
    if (!reader) throw new Error('missing binding fixture')
    admin.remove(reader, s.run)
    expect(admin.try(['get', 'validatingadmissionpolicy', s.policy], { as: carol }).ok).toBe(true)
    const list = admin.try(['get', 'validatingadmissionpolicybindings'], { as: carol })
    expect(list.ok).toBe(false)
    expect(list.stderr).toContain('forbidden')
    // The binding really exists, as the admin sees it.
    expect(admin.run(['get', 'validatingadmissionpolicybinding', s.binding, '-o', 'jsonpath={.spec.policyName}'])).toBe(s.policy)

    await page.getByRole('button', { name: 'Reload' }).click()
    await expect(page.getByText('Unknown', { exact: true }).first()).toBeVisible()
    await expect(page.getByText('Unbound', { exact: true })).toHaveCount(0)
    await expect(page.getByText('No binding uses this policy.')).toHaveCount(0)
    await expect(page.getByText('Bindings · 0')).toHaveCount(0)
    await shot(page, '04-admission')

    // The API answer behind the page says the same.
    const detail = await (await page.request.get(POLICY_API(s.policy), { headers: clusterHeaders(s.clusterId) })).json()
    expect(detail.status).toBe('Unknown')
    expect(detail.bindings).toBeNull()
  } finally {
    await context.close()
  }
})
