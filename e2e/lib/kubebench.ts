import { request, type APIRequestContext } from '@playwright/test'

export function clusterHeaders(id: number) {
  return { 'X-KubeBench-Cluster': String(id) }
}

/** A signed-in session on the KubeBench API (cookie kept by the context). */
export class KubeBench {
  readonly ctx: APIRequestContext
  readonly url: string
  private constructor(ctx: APIRequestContext, url: string) {
    this.ctx = ctx
    this.url = url
  }

  static async open(url: string): Promise<KubeBench> {
    return new KubeBench(await request.newContext({ baseURL: url }), url)
  }

  async login(username: string, password: string): Promise<{ mustChangePassword: boolean }> {
    const r = await this.ctx.post('/api/auth/login', { data: { username, password } })
    if (!r.ok()) throw new Error(`sign-in of ${username} failed: ${r.status()}`)
    return (await r.json()) as { mustChangePassword: boolean }
  }

  async changePassword(currentPassword: string, newPassword: string): Promise<void> {
    await this.send('POST', '/api/auth/password', { currentPassword, newPassword })
  }

  /** Calls the API and throws on a non-2xx answer; returns the parsed JSON. */
  async send<T = unknown>(method: string, path: string, data?: unknown): Promise<T> {
    const r = await this.ctx.fetch(path, { method, data })
    const text = await r.text()
    if (!r.ok()) throw new Error(`${method} ${path.split('?')[0]} -> ${r.status()} ${text.slice(0, 200)}`)
    return (text ? JSON.parse(text) : {}) as T
  }

  /**
   * Marks the running version as seen by the signed-in user. A release build
   * otherwise opens "What's new" over the workbench at the next page load.
   */
  async markVersionSeen(): Promise<void> {
    const { version } = await this.send<{ version: string }>('GET', '/api/version')
    await this.send('PATCH', '/api/auth/me', { lastSeenVersion: version })
  }

  async dispose(): Promise<void> {
    await this.ctx.dispose()
  }
}

export type ClusterEntry = {
  id: number
  name: string
  active: boolean
  /** API server address; empty when the stored kubeconfig cannot be read. */
  server?: string
  allowedNamespaces?: string[]
  impersonation?: Record<string, unknown>
}
