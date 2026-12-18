// Inputs of the suite. scripts/e2e.sh validates them first; these checks keep
// a direct `npx playwright test` run from touching anything on bad input.

function need(name: string): string {
  const v = process.env[name]
  if (!v) throw new Error(`${name} is required`)
  return v
}

export const kubeconfig = (): string => need('KUBECONFIG')
export const baseURL = (): string => need('KUBEBENCH_URL').replace(/\/+$/, '')
export const adminPassword = (): string => need('KUBEBENCH_ADMIN_PASSWORD')
export const image = (): string => process.env.E2E_IMAGE || 'busybox:1.37'
/** Kubeconfig of a second disposable cluster; the two-tab scenario skips without it. */
export const kubeconfig2 = (): string | undefined => process.env.KUBECONFIG2 || undefined
