import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, apiFetch, apiGetList, apiRefusal, isApiError, onSessionLost, qs } from './apiClient'

const unsubscribers: (() => void)[] = []
afterEach(() => unsubscribers.splice(0).forEach((u) => u()))

function sessionListener() {
  const listener = vi.fn()
  unsubscribers.push(onSessionLost(listener))
  return listener
}

function respond(...responses: Response[]) {
  const fetch = vi.spyOn(window, 'fetch')
  for (const response of responses) fetch.mockResolvedValueOnce(response)
  return fetch
}

async function failure(promise: Promise<unknown>): Promise<ApiError> {
  const err = await promise.then(
    () => null,
    (e: unknown) => e,
  )
  if (!isApiError(err)) throw new Error(`expected an ApiError, got ${String(err)}`)
  return err
}

describe('requests', () => {
  it('builds query strings without empty values', () => {
    expect(qs({ a: 'x y', b: undefined, c: null, d: '', e: 0, f: false })).toBe('?a=x+y&e=0&f=false')
    expect(qs({})).toBe('')
  })

  it('sends JSON bodies and reads JSON answers', async () => {
    const fetch = respond(Response.json({ ok: true }))
    await expect(apiFetch('/things', { method: 'POST', body: { name: 'a' }, params: { dryRun: true } })).resolves.toEqual({ ok: true })
    const [url, init] = fetch.mock.calls[0]
    expect(url).toBe('/api/things?dryRun=true')
    expect(init?.body).toBe('{"name":"a"}')
    expect(new Headers(init?.headers).get('Content-Type')).toBe('application/json')
  })
})

describe('refusals', () => {
  it('carries the code, reason and parameters of the error body', async () => {
    respond(Response.json({ error: 'no', code: 'cluster_read_only', reason: 'cluster.read_only', params: { cluster: 'a' } }, { status: 403 }))
    const err = await failure(apiFetch('/x'))
    expect(err).toMatchObject({ status: 403, code: 'cluster_read_only', reason: 'cluster.read_only', params: { cluster: 'a' } })
  })

  it.each([
    [400, 'bad_request'],
    [404, 'not_found'],
    [409, 'conflict'],
    [429, 'rate_limited'],
    [502, 'http_error'],
  ])('maps status %i without a code to %s', async (status, code) => {
    respond(new Response('', { status }))
    expect((await failure(apiFetch('/x'))).code).toBe(code)
  })

  it('uses a short plain-text body as the message, but not an HTML page', async () => {
    respond(
      new Response('  backend exploded \n', { status: 500, headers: { 'Content-Type': 'text/plain' } }),
      new Response('<html>bad gateway</html>', { status: 502, statusText: 'Bad Gateway', headers: { 'Content-Type': 'text/html' } }),
    )
    expect((await failure(apiFetch('/x'))).message).toBe('backend exploded')
    expect((await failure(apiFetch('/x'))).message).toBe('502 Bad Gateway')
  })

  it('turns transport failures into status 0, but lets aborts through', async () => {
    const fetch = vi.spyOn(window, 'fetch').mockRejectedValueOnce(new TypeError('Failed to fetch'))
    expect(await failure(apiFetch('/x'))).toMatchObject({ status: 0, code: 'network' })
    fetch.mockRejectedValueOnce(new DOMException('stop', 'AbortError'))
    await expect(apiFetch('/x')).rejects.toMatchObject({ name: 'AbortError' })
  })
})

describe('session listeners', () => {
  it('hear of a 401 outside /auth and of a required password change', async () => {
    const listener = sessionListener()
    respond(
      Response.json({ code: 'session_expired' }, { status: 401 }),
      Response.json({ code: 'unauthenticated' }, { status: 401 }),
      Response.json({ code: 'password_change_required' }, { status: 403 }),
    )
    await failure(apiFetch('/pods'))
    await failure(apiFetch('/auth/login', { method: 'POST' }))
    await failure(apiFetch('/clusters'))
    expect(listener.mock.calls).toEqual([['session_expired'], ['password_change_required']])
  })

  it('do not hear of other refusals', async () => {
    const listener = sessionListener()
    respond(Response.json({ code: 'forbidden' }, { status: 403 }))
    await failure(apiFetch('/pods'))
    expect(listener).not.toHaveBeenCalled()
  })
})

describe('lists', () => {
  it.each([
    ['5', { remaining: 5 }],
    ['unknown', { remaining: null }],
    ['', { remaining: null }],
    ['-1', { remaining: null }],
  ])('reads X-KubeBench-List-Remaining %j', async (header, truncated) => {
    respond(Response.json([1, 2], { headers: { 'X-KubeBench-List-Remaining': header } }))
    const list = await apiGetList<number>('/pods', { limit: 2 })
    expect([...list]).toEqual([1, 2])
    expect(list.truncated).toEqual(truncated)
  })

  it('leaves complete lists untruncated', async () => {
    respond(Response.json([1]))
    expect((await apiGetList<number>('/pods')).truncated).toBeUndefined()
  })
})

describe('apiRefusal', () => {
  it('returns the refusal of a request an EventSource could not read', async () => {
    const listener = sessionListener()
    respond(Response.json({ error: 'too many', code: 'rate_limited' }, { status: 429 }))
    expect(await apiRefusal('/watch', { topics: 'pods' })).toMatchObject({ status: 429, code: 'rate_limited', message: 'too many' })
    expect(listener).not.toHaveBeenCalled()
  })

  it('returns null and drops the response when the server accepts the request now', async () => {
    const fetch = respond(new Response('event: status\n'))
    expect(await apiRefusal('/watch')).toBeNull()
    expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(true)
  })

  it('returns a network error when the server cannot be reached', async () => {
    vi.spyOn(window, 'fetch').mockRejectedValueOnce(new TypeError('Failed to fetch'))
    expect(await apiRefusal('/watch')).toMatchObject({ status: 0, code: 'network' })
  })
})
