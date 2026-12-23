import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flush } from '@/test/render'
import { ApiError } from '../apiClient'
import { streamLogs } from './logStream'
import { createApiLive } from './watch'

/** An EventSource the test drives: server events, the server's `event: error`, and transport failures. */
class FakeEventSource extends EventTarget {
  static all: FakeEventSource[] = []
  readonly url: string
  closed = false

  constructor(url: string | URL) {
    super()
    this.url = String(url)
    FakeEventSource.all.push(this)
  }

  close() {
    this.closed = true
  }

  /** An event the server sent (`event: <type>`, `data: <data>`). */
  emit(type: string, data: unknown) {
    this.dispatchEvent(new MessageEvent(type, { data: typeof data === 'string' ? data : JSON.stringify(data) }))
  }

  /** The browser lost (or never got) the connection. */
  fail() {
    this.dispatchEvent(new Event('error'))
  }
}

function source(): FakeEventSource {
  const last = FakeEventSource.all.at(-1)
  if (!last) throw new Error('no EventSource was opened')
  return last
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('EventSource', FakeEventSource)
})
afterEach(() => vi.unstubAllGlobals())

function watchHandlers() {
  return { onStatus: vi.fn(), onChange: vi.fn(), onEnd: vi.fn(), onFailure: vi.fn() }
}

describe('watch stream', () => {
  it('reports statuses and changes, and closes on the server end', () => {
    const handlers = watchHandlers()
    createApiLive().watch(['pods', 'deployments'], handlers)
    expect(source().url).toBe('/api/watch?topics=pods%2Cdeployments')
    source().emit('status', { topic: 'pods', mode: 'live' })
    source().emit('change', { topic: 'pods', namespace: 'shop' })
    source().emit('end', { error: 'the cluster connection was closed' })
    source().emit('change', { topic: 'pods', namespace: 'shop' })
    expect(handlers.onStatus).toHaveBeenCalledWith({ topic: 'pods', mode: 'live' })
    expect(handlers.onChange).toHaveBeenCalledOnce()
    expect(handlers.onEnd).toHaveBeenCalledWith('the cluster connection was closed')
    expect(source().closed).toBe(true)
    expect(handlers.onFailure).not.toHaveBeenCalled()
  })

  it('reports a broken open stream as a network failure without asking the server', () => {
    const fetch = vi.spyOn(window, 'fetch')
    const handlers = watchHandlers()
    createApiLive().watch(['pods'], handlers)
    source().emit('status', { topic: 'pods', mode: 'live' })
    source().fail()
    source().fail()
    expect(handlers.onFailure).toHaveBeenCalledOnce()
    expect(handlers.onFailure.mock.calls[0][0]).toMatchObject({ status: 0, code: 'network' })
    expect(source().closed).toBe(true)
    expect(fetch).not.toHaveBeenCalled()
  })

  it('fetches why a stream that never opened was refused', async () => {
    vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({ error: 'too many', code: 'rate_limited' }, { status: 429 }))
    const handlers = watchHandlers()
    createApiLive().watch(['pods'], handlers)
    source().fail()
    expect(source().closed).toBe(true)
    await flush()
    expect(handlers.onFailure).toHaveBeenCalledOnce()
    expect(handlers.onFailure.mock.calls[0][0]).toBeInstanceOf(ApiError)
    expect(handlers.onFailure.mock.calls[0][0]).toMatchObject({ status: 429, code: 'rate_limited' })
  })

  it('reports a network failure when the refused request is accepted on the second try', async () => {
    vi.spyOn(window, 'fetch').mockResolvedValueOnce(new Response(''))
    const handlers = watchHandlers()
    createApiLive().watch(['pods'], handlers)
    source().fail()
    await flush()
    expect(handlers.onFailure.mock.calls[0][0]).toMatchObject({ status: 0, code: 'network' })
  })

  it('reports nothing once the caller closed it, not even a refusal still being fetched', async () => {
    vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({ code: 'rate_limited' }, { status: 429 }))
    const handlers = watchHandlers()
    const stream = createApiLive().watch(['pods'], handlers)
    source().fail()
    stream.close()
    await flush()
    source().emit('status', { topic: 'pods', mode: 'live' })
    expect(handlers.onFailure).not.toHaveBeenCalled()
    expect(handlers.onStatus).not.toHaveBeenCalled()
  })
})

function logHandlers() {
  return { onOpen: vi.fn(), onPods: vi.fn(), onLine: vi.fn(), onError: vi.fn(), onEnd: vi.fn(), onFailure: vi.fn() }
}

describe('log stream', () => {
  it('opens with the first pods event and reports later ones as changes', () => {
    const handlers = logHandlers()
    streamLogs({ namespace: 'shop', selector: 'app=web', tail: 10 }, handlers)
    expect(source().url).toBe('/api/logs/stream?ns=shop&selector=app%3Dweb&tail=10')
    source().emit('pods', { pods: ['web-1/app'], total: 1 })
    source().emit('message', 'hello')
    source().emit('pods', { pods: ['web-1/app', 'web-2/app'], total: 2 })
    expect(handlers.onOpen).toHaveBeenCalledWith(['web-1/app'], 1)
    expect(handlers.onLine).toHaveBeenCalledWith('hello')
    expect(handlers.onPods).toHaveBeenCalledWith(['web-1/app', 'web-2/app'], 2)
  })

  it('keeps going after the server reports one failing log, and closes on its end', () => {
    const handlers = logHandlers()
    streamLogs({ namespace: 'shop', pod: 'web-1' }, handlers)
    source().emit('pods', { pods: ['web-1/app'], total: 1 })
    source().emit('error', { error: 'container web-1/app ended' })
    expect(handlers.onError).toHaveBeenCalledWith('container web-1/app ended')
    expect(source().closed).toBe(false)
    source().emit('message', 'more')
    expect(handlers.onLine).toHaveBeenCalledWith('more')
    source().emit('end', '')
    expect(handlers.onEnd).toHaveBeenCalledOnce()
    expect(source().closed).toBe(true)
    expect(handlers.onFailure).not.toHaveBeenCalled()
  })

  it('tells a transport failure from the server error event', async () => {
    const fetch = vi.spyOn(window, 'fetch')
    const handlers = logHandlers()
    streamLogs({ namespace: 'shop', pod: 'web-1' }, handlers)
    source().emit('pods', { pods: ['web-1/app'], total: 1 })
    source().fail()
    expect(handlers.onError).not.toHaveBeenCalled()
    expect(handlers.onFailure.mock.calls[0][0]).toMatchObject({ status: 0, code: 'network' })
    expect(source().closed).toBe(true)
    expect(fetch).not.toHaveBeenCalled()
  })

  it('fetches why a log stream that never opened was refused', async () => {
    vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({ error: 'gone', code: 'not_found' }, { status: 404 }))
    const handlers = logHandlers()
    streamLogs({ namespace: 'shop', pod: 'web-1' }, handlers)
    source().fail()
    await flush()
    expect(handlers.onFailure.mock.calls[0][0]).toMatchObject({ status: 404, code: 'not_found' })
  })

  it('reports nothing after close', async () => {
    vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({ code: 'not_found' }, { status: 404 }))
    const handlers = logHandlers()
    const stream = streamLogs({ namespace: 'shop', pod: 'web-1' }, handlers)
    source().fail()
    stream.close()
    await flush()
    source().emit('message', 'late')
    expect(handlers.onFailure).not.toHaveBeenCalled()
    expect(handlers.onLine).not.toHaveBeenCalled()
  })
})
