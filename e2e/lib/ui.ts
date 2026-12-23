import { expect, type Browser, type BrowserContext, type Locator, type Page } from '@playwright/test'
import { baseURL } from './env.ts'
import type { Person, State } from './fixtures.ts'

/**
 * Picks the account type on the sign-in form. With a directory configured the
 * form offers several and starts with the directory; without one there is no choice.
 */
export async function pickAccount(page: Page, account = 'KubeBench account'): Promise<void> {
  const methods = (await (await page.request.get('/api/auth/methods')).json()) as { providers?: { type: string }[] }
  if (!methods.providers?.some((p) => p.type === 'password')) return
  const choice = page.getByRole('radio', { name: account, exact: true })
  await choice.click()
  await expect(choice).toHaveAttribute('aria-checked', 'true')
}

/** Types a password without it appearing in a logged fill action or an error message. */
export async function fillSecret(field: Locator, value: string): Promise<void> {
  await expect.poll(() => field.isEditable()).toBe(true)
  try {
    // Use the native setter so the form receives the change without logging a fill action.
    await field.evaluate((input: HTMLInputElement, v) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, v)
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }, value)
  } catch {
    throw new Error('password entry failed')
  }
}

/**
 * Signs in through the login form and waits for the workbench (status bar shows the session).
 * `account` names the account type when the form offers several (default: a local account).
 */
export async function signIn(page: Page, who: { username: string; password: string }, account?: string): Promise<void> {
  await page.goto('/')
  await pickAccount(page, account)
  await page.getByLabel('Username').fill(who.username)
  await fillSecret(page.getByLabel('Password'), who.password)
  await page.getByRole('button', { name: 'Sign In', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Toggle Panel' })).toBeVisible()
}

/** A fresh browser context (own cookies) signed in as `who`. */
export async function session(browser: Browser, who: Person | { username: string; password: string }): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({ baseURL: baseURL(), viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  await signIn(page, who)
  return { context, page }
}

/** Picks a namespace in the status bar's filter. */
export async function selectNamespace(page: Page, namespace: string): Promise<void> {
  await page.getByTitle('Namespace filter').click()
  await page.getByText(namespace, { exact: true }).first().click()
}

/** Opens a resource list from the Workloads sidebar. */
export async function openWorkload(page: Page, name: 'Pods' | 'Deployments'): Promise<void> {
  await page.getByText(name, { exact: true }).first().click()
}

/** Screenshot for the run output. Taken only while no credential is on screen. */
export async function shot(page: Page, name: string): Promise<void> {
  await page.screenshot({ path: `screenshots/${name}.png` })
}

/** An earlier two-tab failure may have left the admin on the second cluster. */
export async function primaryAdmin(browser: Browser, s: State) {
  const signed = await session(browser, { username: 'admin', password: s.adminPassword })
  if (s.second) {
    const response = await signed.page.request.post(`/api/clusters/activate?id=${s.clusterId}`)
    expect(response.ok()).toBe(true)
    await signed.page.reload()
  }
  return signed
}
