import { expect, type Browser, type BrowserContext, type Page } from '@playwright/test'
import { baseURL } from './env.ts'
import type { Person, State } from './fixtures.ts'

/** Signs in through the login form and waits for the workbench (status bar shows the session). */
export async function signIn(page: Page, who: { username: string; password: string }): Promise<void> {
  await page.goto('/')
  await page.getByLabel('Username').fill(who.username)
  const field = page.getByLabel('Password')
  await expect.poll(() => field.isEditable()).toBe(true)
  try {
    // Use the native setter so the form receives the change without logging a fill action.
    await field.evaluate((input: HTMLInputElement, value) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value)
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }, who.password)
  } catch {
    throw new Error('password entry failed')
  }
  await page.getByRole('button', { name: 'Sign In' }).click()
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
    const response = await signed.page.request.post('/api/clusters/activate?name=' + encodeURIComponent(s.clusterName))
    expect(response.ok()).toBe(true)
    await signed.page.reload()
  }
  return signed
}
