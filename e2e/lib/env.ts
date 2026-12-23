// Inputs of the suite. scripts/e2e.sh validates them first, but setup and
// teardown also run from a direct `npx playwright test` or `node e2e/lib/cli.ts`,
// so they repeat the safety checks here: assertDisposableTarget() before
// anything else, and fixtures.ts matches KUBECONFIG's API server against the
// clusters KubeBench manages before it changes anything.
import { execFileSync } from 'node:child_process'

function need(name: string): string {
  const v = process.env[name]
  if (!v) throw new Error(`${name} is required`)
  return v
}

export const kubeconfig = (): string => need('KUBECONFIG')
export const baseURL = (): string => need('KUBEBENCH_URL').replace(/\/+$/, '')
export const adminPassword = (): string => need('KUBEBENCH_ADMIN_PASSWORD')
export const image = (): string => process.env.E2E_IMAGE || 'busybox:1.37'
/** Kubeconfig of a second disposable cluster; required for the two-tab scenario unless E2E_SINGLE_CLUSTER=1. */
export const kubeconfig2 = (): string | undefined => process.env.KUBECONFIG2 || undefined

/**
 * The identity-provider fixtures (an OIDC provider and an LDAP directory in the
 * first cluster, which KubeBench was started with): only with E2E_IDP=1, as
 * scripts/e2e-k3d.sh deploys them. The provider users share E2E_IDP_PASSWORD.
 */
export const idp = (): { password: string } | undefined =>
  process.env.E2E_IDP === '1' ? { password: need('E2E_IDP_PASSWORD') } : undefined

/** A refusal to work on the target; its message is safe to show as it is. */
export class TargetError extends Error {}

type Target = { context: string; server: string }

/** The current context of one kubeconfig file and its API server, read offline. */
function target(name: string, path: string): Target {
  if (path.includes(':')) throw new TargetError(`${name} must name one readable file`)
  let view: { 'current-context'?: string; clusters?: { cluster?: { server?: string } }[] }
  try {
    const out = execFileSync('kubectl', ['--kubeconfig', path, 'config', 'view', '--minify', '-o', 'json'], {
      encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
    })
    view = JSON.parse(out)
  } catch {
    throw new TargetError(`cannot read a current context from ${path}`)
  }
  const context = view['current-context'] ?? ''
  const server = view.clusters?.[0]?.cluster?.server ?? ''
  if (!context) throw new TargetError(`no current context in ${path}`)
  if (!server) throw new TargetError(`no API server for context '${context}' in ${path}`)
  return { context, server }
}

/** The API server of the kubeconfig's current context. */
export const apiServer = (path: string, name = 'KUBECONFIG'): string => target(name, path).server

/**
 * Refuses KUBECONFIG and KUBECONFIG2 unless their current context is a k3d,
 * kind or minikube cluster, the rule scripts/e2e.sh applies; E2E_ALLOW_ANY_CLUSTER=1
 * overrides it.
 */
export function assertDisposableTarget(): void {
  const configs: [string, string][] = [['KUBECONFIG', kubeconfig()]]
  const second = kubeconfig2()
  if (second) configs.push(['KUBECONFIG2', second])
  for (const [name, path] of configs) {
    const { context } = target(name, path)
    if (process.env.E2E_ALLOW_ANY_CLUSTER !== '1' && !/^(k3d|kind|minikube)-/.test(context)) {
      throw new TargetError(`context '${context}' is not a disposable k3d/kind/minikube cluster (E2E_ALLOW_ANY_CLUSTER=1 overrides)`)
    }
  }
}

/**
 * An API server address in a comparable form: scheme (https when missing)
 * and host lower-cased, the scheme's default port and trailing slashes dropped.
 */
export function normalizeServer(server: string): string {
  const raw = server.trim()
  let url: URL
  try {
    url = new URL(/^[a-z][a-z0-9+.-]*:\/\//i.test(raw) ? raw : 'https://' + raw)
  } catch {
    return raw
  }
  return `${url.protocol}//${url.host}${url.pathname.replace(/\/+$/, '')}`
}

export const sameServer = (a: string | undefined, b: string | undefined): boolean =>
  !!a && !!b && normalizeServer(a) === normalizeServer(b)
