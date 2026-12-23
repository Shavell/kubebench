import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, errorMessage } from '@/data/apiClient'
import { registerQuery, type QueryHandle } from '@/data/invalidation'
import type { LiveProvider } from '@/data/providers'
import type { WatchHandlers } from '@/data/streams'
import type { WatchTopicMode } from '@/data/types'
import { MAX_STREAM_TOPICS, startLiveUpdates } from './liveController'
import { OFF_STATUS, setLiveStatus, useLiveStore } from './liveStore'

/** One stream the controller opened through the fake provider. */
interface FakeStream {
  topics: readonly string[]
  handlers: WatchHandlers
  closed: boolean
  /** Sends a status for each topic (all of them by default), as the server does when it opens. */
  open(mode?: WatchTopicMode, topics?: readonly string[]): void
}

let streams: FakeStream[] = []
let stop: (() => void) | null = null
const views: QueryHandle[] = []

const live: LiveProvider = {
  watch(topics, handlers) {
    const stream: FakeStream = {
      topics: [...topics],
      handlers,
      closed: false,
      open(mode = 'live', only = topics) {
        for (const topic of only) handlers.onStatus({ topic, mode })
      },
    }
    streams.push(stream)
    return {
      close: () => {
        stream.closed = true
      },
    }
  },
}

function last(): FakeStream {
  const stream = streams.at(-1)
  if (!stream) throw new Error('no stream was opened')
  return stream
}

/** A mounted query of `topics`; counts its reads, which end at once. */
function view(topics: readonly string[], namespace?: string) {
  const runs = { count: 0 }
  const handle: QueryHandle = registerQuery({ topics, namespace }, () => {
    runs.count++
    handle.begin()
    handle.end()
  })
  views.push(handle)
  return { runs, unmount: () => handle.unregister() }
}

function start() {
  stop = startLiveUpdates(live)
}

/** Lets the topics of mounted views settle (TOPICS_SETTLE_MS). */
function settle() {
  vi.advanceTimersByTime(250)
}

const network = () => new ApiError(0, 'network', 'offline')

beforeEach(() => {
  vi.useFakeTimers()
  streams = []
})

afterEach(() => {
  stop?.()
  stop = null
  views.splice(0).forEach((v) => v.unregister())
  setLiveStatus(OFF_STATUS)
  vi.useRealTimers()
})

describe('stream replacement', () => {
  it('opens one stream for the topics of the mounted views', () => {
    view(['pods'])
    view(['deployments', 'pods'])
    start()
    expect(streams).toHaveLength(1)
    expect(last().topics).toEqual(['deployments', 'pods'])
    expect(useLiveStore.getState().state).toBe('connecting')
    last().open()
    expect(useLiveStore.getState()).toMatchObject({ state: 'live', watched: ['deployments', 'pods'], polled: [] })
  })

  it('waits for mounted views to settle before opening a replacement', () => {
    view(['pods'])
    start()
    last().open()
    view(['services'])
    vi.advanceTimersByTime(100)
    view(['secrets'])
    vi.advanceTimersByTime(249)
    expect(streams).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(streams).toHaveLength(2)
    expect(last().topics).toEqual(['pods', 'secrets', 'services'])
  })

  it('closes the old stream only once the replacement sent its first status', () => {
    view(['pods'])
    start()
    const first = last()
    first.open()
    view(['services'])
    settle()
    const second = last()
    expect(first.closed).toBe(false)
    second.open('starting', ['pods'])
    expect(first.closed).toBe(true)
    expect(second.closed).toBe(false)
  })

  it('does not open a stream when the topics are already covered, and closes it when no view is left', () => {
    const pods = view(['pods'])
    start()
    last().open()
    const sub = view(['pods'], 'shop')
    settle()
    expect(streams).toHaveLength(1)
    sub.unmount()
    pods.unmount()
    settle()
    expect(last().closed).toBe(true)
    expect(useLiveStore.getState().state).toBe('live')
  })

  it('keeps the open stream when the replacement is refused, and tries again a minute later', () => {
    view(['pods'])
    start()
    const first = last()
    first.open()
    view(['services'])
    settle()
    last().handlers.onFailure(new ApiError(429, 'rate_limited', 'too many streams'))
    expect(first.closed).toBe(false)
    vi.advanceTimersByTime(59_999)
    expect(streams).toHaveLength(2)
    vi.advanceTimersByTime(1)
    expect(streams).toHaveLength(3)
    expect(last().topics).toEqual(['pods', 'services'])
  })

  it('does not retry a replacement refused because the session is gone', () => {
    view(['pods'])
    start()
    last().open()
    view(['services'])
    settle()
    last().handlers.onFailure(new ApiError(401, 'session_expired', 'signed out'))
    vi.advanceTimersByTime(120_000)
    expect(streams).toHaveLength(2)
  })

  it('ignores the end of a stream it no longer uses', () => {
    view(['pods'])
    start()
    const first = last()
    first.open()
    view(['services'])
    settle()
    last().open()
    expect(first.closed).toBe(true)
    // A closed stream reports nothing more; one that does anyway must not reconnect anything.
    first.handlers.onEnd('closed')
    expect(useLiveStore.getState().state).toBe('live')
    // No reconnect is pending: new topics are subscribed as soon as they settle.
    view(['secrets'])
    settle()
    expect(streams).toHaveLength(3)
  })
})

describe('refreshes', () => {
  it('passes changes of the open stream on to the views of the topic and namespace', () => {
    const shop = view(['pods'], 'shop')
    const other = view(['pods'], 'other')
    start()
    last().open()
    vi.advanceTimersByTime(20_000)
    const before = [shop.runs.count, other.runs.count]
    last().handlers.onChange({ topic: 'pods', namespace: 'shop' })
    expect(shop.runs.count).toBe(before[0] + 1)
    expect(other.runs.count).toBe(before[1])
  })

  it('refreshes a topic once its informer synced', () => {
    const pods = view(['pods'])
    start()
    last().open('starting')
    expect(pods.runs.count).toBe(0)
    last().open('live')
    expect(pods.runs.count).toBe(1)
  })

  it('refreshes every view exactly once when a stream opens after the previous one ended', () => {
    const pods = view(['pods'])
    const services = view(['services'])
    start()
    last().open('starting')
    last().open('live')
    vi.advanceTimersByTime(20_000)
    const before = [pods.runs.count, services.runs.count]
    last().handlers.onEnd('the cluster connection was closed')
    expect(useLiveStore.getState().state).toBe('connecting')
    vi.advanceTimersByTime(499)
    expect(streams).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(streams).toHaveLength(2)
    last().open('live')
    vi.advanceTimersByTime(20_000)
    expect([pods.runs.count - before[0], services.runs.count - before[1]]).toEqual([1, 1])
  })

  it('does not refresh on changes of a stream that is being replaced', () => {
    const pods = view(['pods'])
    start()
    const first = last()
    first.open()
    vi.advanceTimersByTime(20_000)
    const before = pods.runs.count
    view(['services'])
    settle()
    const second = last()
    second.handlers.onChange({ topic: 'pods', namespace: '' })
    expect(pods.runs.count).toBe(before)
    first.handlers.onChange({ topic: 'pods', namespace: '' })
    expect(pods.runs.count).toBe(before + 1)
  })
})

describe('failures', () => {
  it('backs off from 1 s to 15 s while the server is unreachable and starts over after a success', () => {
    view(['pods'])
    start()
    const waits: number[] = []
    for (let i = 0; i < 6; i++) {
      const count = streams.length
      last().handlers.onFailure(network())
      let waited = 0
      while (streams.length === count) {
        vi.advanceTimersByTime(100)
        waited += 100
      }
      waits.push(waited)
    }
    expect(waits).toEqual([1_000, 2_000, 4_000, 8_000, 15_000, 15_000])
    expect(useLiveStore.getState().state).toBe('offline')
    last().open()
    expect(useLiveStore.getState().state).toBe('live')
    last().handlers.onFailure(network())
    vi.advanceTimersByTime(999)
    const count = streams.length
    vi.advanceTimersByTime(1)
    expect(streams.length).toBe(count + 1)
  })

  it('reconnects at once when the browser is back online', () => {
    view(['pods'])
    start()
    for (let i = 0; i < 4; i++) {
      last().handlers.onFailure(network())
      vi.advanceTimersByTime(15_000)
    }
    last().handlers.onFailure(network())
    const count = streams.length
    window.dispatchEvent(new Event('online'))
    expect(streams.length).toBe(count + 1)
  })

  it('polls with the reason when the server refuses the stream, and retries after a minute', () => {
    view(['pods'])
    start()
    last().handlers.onFailure(new ApiError(503, 'unavailable', 'rebuilding'))
    expect(useLiveStore.getState()).toMatchObject({ state: 'polling', reason: 'rebuilding' })
    vi.advanceTimersByTime(59_999)
    expect(streams).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(streams).toHaveLength(2)
  })

  it.each(['unauthenticated', 'session_expired', 'password_change_required'])('never retries after %s', (code) => {
    view(['pods'])
    start()
    last().handlers.onFailure(new ApiError(401, code, 'signed out'))
    vi.advanceTimersByTime(10 * 60_000)
    expect(streams).toHaveLength(1)
    expect(useLiveStore.getState().state).toBe('polling')
  })
})

describe('limits and shutdown', () => {
  it('watches at most MAX_STREAM_TOPICS topics and reports the others as polled', () => {
    const topics = Array.from({ length: MAX_STREAM_TOPICS + 2 }, (_, i) => `r${String(i).padStart(2, '0')}`)
    view(topics)
    start()
    expect(last().topics).toHaveLength(MAX_STREAM_TOPICS)
    last().open()
    const { polled, watched } = useLiveStore.getState()
    expect(watched).toHaveLength(MAX_STREAM_TOPICS)
    expect(polled.map((p) => [p.topic, p.overflow])).toEqual([
      ['r32', true],
      ['r33', true],
    ])
  })

  it('lists the topics the server polls with its reason', () => {
    view(['pods', 'widgets.example.com'])
    start()
    last().handlers.onStatus({ topic: 'pods', mode: 'live' })
    last().handlers.onStatus({ topic: 'widgets.example.com', mode: 'polling', reason: 'not served' })
    expect(useLiveStore.getState()).toMatchObject({
      state: 'live',
      watched: ['pods'],
      polled: [{ topic: 'widgets.example.com', reason: 'not served', overflow: false }],
    })
  })

  it('closes both streams and clears its timers when stopped', () => {
    view(['pods'])
    start()
    const first = last()
    first.open()
    view(['services'])
    settle()
    const second = last()
    stop?.()
    stop = null
    expect(first.closed && second.closed).toBe(true)
    view(['secrets'])
    expect(vi.getTimerCount()).toBe(0)
  })

  it('clears a pending retry when stopped', () => {
    view(['pods'])
    start()
    last().handlers.onFailure(network())
    stop?.()
    stop = null
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('invalid topics', () => {
  it('leaves topics the server would refuse out of the stream and reports them as polled', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    view(['Pods', 'pods'])
    view(['Pods'])
    start()
    expect(last().topics).toEqual(['pods'])
    last().open()
    const { state, polled, watched } = useLiveStore.getState()
    expect(state).toBe('live')
    expect(watched).toEqual(['pods'])
    expect(polled).toHaveLength(1)
    expect(polled[0]).toMatchObject({ topic: 'Pods', overflow: false })
    expect(polled[0].reason).toContain('Pods')
    expect(warn).toHaveBeenCalledOnce()
  })

  it('opens no stream when every topic is invalid', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    view(['Pods', 'a,b'])
    start()
    expect(streams).toHaveLength(0)
    const { state, polled } = useLiveStore.getState()
    expect(state).toBe('polling')
    expect(polled.map((p) => p.topic)).toEqual(['Pods', 'a,b'])
  })

  it('still subscribes the other new topics when an invalid one is added to an open stream', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    view(['pods'])
    start()
    last().open()
    view(['services', 'Bad Topic'])
    settle()
    expect(streams).toHaveLength(2)
    expect(last().topics).toEqual(['pods', 'services'])
    last().open()
    expect(useLiveStore.getState()).toMatchObject({ state: 'live', watched: ['pods', 'services'] })
    expect(useLiveStore.getState().polled.map((p) => p.topic)).toEqual(['Bad Topic'])
  })

  it('does not count invalid topics against the per-stream limit', () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const topics = Array.from({ length: MAX_STREAM_TOPICS }, (_, i) => `r${String(i).padStart(2, '0')}`)
    view(['BAD', ...topics])
    start()
    expect(last().topics).toEqual(topics)
  })
})

describe('changes around a new stream', () => {
  it('refreshes the topics the old stream carried once the replacement took over', () => {
    const pods = view(['pods'])
    start()
    last().open('starting')
    last().open('live')
    vi.advanceTimersByTime(20_000)
    const before = pods.runs.count
    // A pods change may still be waiting in the old stream when it is closed.
    view(['services'])
    settle()
    last().open('live')
    vi.advanceTimersByTime(20_000)
    expect(pods.runs.count - before).toBe(1)
  })

  it('refreshes a view once when its topic is first live on a stream, even without a sync', () => {
    const pods = view(['pods'])
    start()
    // The informer was already synced for another user: the first status is live.
    last().open('live')
    vi.advanceTimersByTime(20_000)
    expect(pods.runs.count).toBe(1)
    last().open('live')
    vi.advanceTimersByTime(20_000)
    expect(pods.runs.count).toBe(1)
  })

  it('refreshes a newly opened view once its topic is live on the replacement', () => {
    view(['pods'])
    start()
    last().open('live')
    const services = view(['services'])
    settle()
    last().open('starting', ['pods', 'services'])
    expect(services.runs.count).toBe(0)
    last().open('live', ['services'])
    vi.advanceTimersByTime(20_000)
    expect(services.runs.count).toBe(1)
  })
})

describe('views the open stream does not cover', () => {
  const polledTopics = () => useLiveStore.getState().polled.map((p) => p.topic)

  it.each([
    ['too many streams', new ApiError(429, 'rate_limited', 'too many live-update streams')],
    ['a rebuilding cluster connection', new ApiError(503, 'unavailable', 'the cluster connection is being rebuilt', { reason: 'cluster.rebuilding' })],
  ])('polls the new topics while the replacement is refused for %s, until it takes over', (_, refusal) => {
    view(['pods'])
    start()
    const first = last()
    first.open()
    const pvcs = view(['persistentvolumeclaims'])
    settle()
    last().handlers.onFailure(refusal)
    expect(useLiveStore.getState()).toMatchObject({ state: 'degraded', watched: ['pods'] })
    expect(useLiveStore.getState().polled).toEqual([
      { topic: 'persistentvolumeclaims', reason: errorMessage(refusal), overflow: false, pending: false },
    ])
    vi.advanceTimersByTime(60_000)
    const retried = last()
    expect(retried.topics).toEqual(['persistentvolumeclaims', 'pods'])
    retried.open()
    vi.advanceTimersByTime(20_000)
    expect(first.closed).toBe(true)
    expect(useLiveStore.getState()).toMatchObject({ state: 'live', polled: [], watched: ['persistentvolumeclaims', 'pods'] })
    expect(pvcs.runs.count).toBe(1)
  })

  it('reports the topics of views mounted while a retry is pending', () => {
    view(['pods'])
    start()
    last().open()
    view(['services'])
    settle()
    last().handlers.onFailure(new ApiError(429, 'rate_limited', 'too many'))
    const count = streams.length
    view(['secrets'])
    settle()
    expect(streams).toHaveLength(count)
    expect(polledTopics()).toEqual(['secrets', 'services'])
    vi.advanceTimersByTime(60_000)
    expect(last().topics).toEqual(['pods', 'secrets', 'services'])
  })

  it('lists new topics as waiting while their replacement opens', () => {
    view(['pods'])
    start()
    last().open()
    view(['services'])
    settle()
    expect(useLiveStore.getState()).toMatchObject({
      state: 'live',
      polled: [{ topic: 'services', reason: '', overflow: false, pending: true }],
    })
  })

  it('polls the new topics when the replacement ends before it opened', () => {
    view(['pods'])
    start()
    last().open()
    view(['services'])
    settle()
    last().handlers.onEnd('closed')
    expect(polledTopics()).toEqual(['services'])
    vi.advanceTimersByTime(500)
    last().open()
    expect(useLiveStore.getState()).toMatchObject({ state: 'live', polled: [] })
  })

  it('drops topics no view reads any more', () => {
    view(['pods'])
    const services = view(['services'])
    start()
    last().open()
    services.unmount()
    settle()
    expect(useLiveStore.getState()).toMatchObject({ state: 'live', watched: ['pods'], polled: [] })
  })
})
