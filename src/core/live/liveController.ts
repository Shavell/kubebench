import { reasonText } from '@/core/reasons'
import { errorMessage, type ApiError } from '@/data/apiClient'
import { clusterPin } from '@/data/clusterPin'
import { getWatchedTopics, onWatchedTopicsChange, refreshData, refreshTopics } from '@/data/invalidation'
import type { LiveProvider } from '@/data/providers'
import type { WatchStream } from '@/data/streams'
import type { WatchTopicStatus } from '@/data/types'
import { setLiveStatus, type LiveState, type PolledTopic } from './liveStore'
import { isWatchableTopic } from './topics'

/** The server's limit of topics per stream (backend maxWatchTopics). */
export const MAX_STREAM_TOPICS = 32
/** Mounting and unmounting views changes topics in bursts; wait for them to settle. */
const TOPICS_SETTLE_MS = 250
/** Reconnect backoff while the server is unreachable. */
const RECONNECT_MIN_MS = 1_000
const RECONNECT_MAX_MS = 15_000
/** After the server ended a stream (e.g. its cluster connection was rebuilt). */
const ENDED_RECONNECT_MS = 500
/** After the server refused a stream. */
const REFUSED_RETRY_MS = 60_000

/** Refusals that retrying cannot fix: the session is gone (the session guard signs out). */
const FINAL_CODES = new Set(['unauthenticated', 'session_expired', 'password_change_required'])

/** How the topics of the mounted views are covered. */
interface TopicPlan {
  /** What the stream subscribes to: the first MAX_STREAM_TOPICS valid topics. */
  stream: readonly string[]
  /** Valid topics beyond the limit. */
  overflow: readonly string[]
  /** Topics the server would refuse the whole stream for (a plugin's typo, say). */
  invalid: readonly string[]
}

function topicPlan(): TopicPlan {
  const wanted = getWatchedTopics()
  const valid = wanted.filter(isWatchableTopic)
  return {
    stream: valid.slice(0, MAX_STREAM_TOPICS),
    overflow: valid.slice(MAX_STREAM_TOPICS),
    invalid: wanted.filter((t) => !isWatchableTopic(t)),
  }
}

/** Topics that are refreshed on a timer whatever the stream does: invalid ones, and those beyond the limit. */
function unstreamed(plan: TopicPlan): PolledTopic[] {
  return [
    ...plan.invalid.map((topic) => ({
      topic,
      reason: reasonText('watch.invalid_topic', { topic }, `invalid topic "${topic}"`),
      overflow: false,
      pending: false,
    })),
    ...plan.overflow.map((topic) => ({ topic, reason: '', overflow: true, pending: false })),
  ]
}

interface Connection {
  topics: readonly string[]
  stream: WatchStream | null
  /** The server sent the first status: the stream is open. */
  opened: boolean
  statuses: Map<string, WatchTopicStatus>
  /** Topics whose views were refreshed since this stream reports them live. */
  refreshed: Set<string>
}

/**
 * Keeps one live-update stream open for the topics of the mounted queries
 * and turns its changes into scoped refreshes (design §7.10):
 * - when views need topics the stream lacks, a new stream opens and
 *   replaces the old one once it is open (no gap without a stream);
 *   unneeded topics are dropped at the next replacement;
 * - topics the server would refuse the whole stream for stay out of it and
 *   are polled (and reported once in the console);
 * - a topic that a stream first reports live (or live again after starting
 *   or polling), the topics a replacement takes over from the old stream,
 *   and every view after a reconnect refresh once: changes may have been
 *   missed meanwhile;
 * - an unreachable server is retried with backoff (`offline`), a refused
 *   stream after a minute (`polling`, with the reason).
 * Returns the function that stops it.
 */
export function startLiveUpdates(live: LiveProvider): () => void {
  let stopped = false
  let current: Connection | null = null
  let next: Connection | null = null
  let settleTimer: ReturnType<typeof setTimeout> | undefined
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let failures = 0
  let failure: ApiError | null = null
  /** Why the replacement for newly mounted views was refused (the open stream goes on). */
  let nextFailure: ApiError | null = null
  /** Views may be stale: refresh them all once a stream is open again. */
  let missedChanges = false
  /** Invalid topics already reported in the console. */
  const warned = new Set<string>()

  const publish = () => {
    if (stopped) return
    const plan = topicPlan()
    const extra = unstreamed(plan)
    if (!current?.opened) {
      const idle = plan.invalid.length ? 'polling' : 'live'
      const state = failure ? (failure.status === 0 ? 'offline' : 'polling') : plan.stream.length ? 'connecting' : idle
      setLiveStatus({ state, reason: failure ? errorMessage(failure) : null, polled: extra, watched: [] })
      return
    }
    const wanted = new Set(plan.stream)
    const polled: PolledTopic[] = []
    const watched: string[] = []
    for (const topic of current.topics) {
      if (!wanted.has(topic)) continue // no view reads it any more
      const status = current.statuses.get(topic)
      if (status?.mode === 'polling') {
        const reason = reasonText(status.reasonCode, status.reasonParams, status.reason ?? '')
        polled.push({ topic, reason, overflow: false, pending: false })
      }
      else watched.push(topic)
    }
    // Topics of newly mounted views the open stream lacks: polled until a
    // replacement covers them.
    const refused = nextFailure ? errorMessage(nextFailure) : null
    const uncovered: PolledTopic[] = plan.stream
      .filter((topic) => !current?.topics.includes(topic))
      .map((topic) => ({ topic, reason: refused ?? '', overflow: false, pending: refused === null }))
    let state: LiveState = watched.length || (uncovered.length && !refused) ? 'live' : 'polling'
    if (state === 'live' && refused && uncovered.length) state = 'degraded'
    setLiveStatus({
      state,
      reason: refused && uncovered.length ? refused : null,
      polled: [...polled, ...uncovered, ...extra],
      watched,
    })
  }

  const close = (conn: Connection | null) => {
    conn?.stream?.close()
  }

  const retry = (ms: number) => {
    clearTimeout(retryTimer)
    retryTimer = setTimeout(() => {
      retryTimer = undefined
      sync()
    }, ms)
  }

  const open = (topics: readonly string[]) => {
    if (clusterPin.changedTo() !== null) return
    const conn: Connection = { topics, stream: null, opened: false, statuses: new Map(), refreshed: new Set() }
    if (current) {
      close(next)
      next = conn
    } else {
      current = conn
    }
    conn.stream = live.watch(topics, {
      onStatus: (status) => {
        if (conn === next) {
          // The replacement is open: it takes over. Changes the old stream
          // had not sent yet are lost with it, so the topics both carry are
          // refreshed once.
          const carried = current?.opened ? conn.topics.filter((t) => current?.topics.includes(t)) : []
          close(current)
          current = conn
          next = null
          nextFailure = null
          if (carried.length) {
            carried.forEach((t) => conn.refreshed.add(t))
            refreshTopics(carried.map((topic) => ({ topic, namespace: '' })))
          }
        }
        if (conn !== current) return
        const firstOpen = !conn.opened
        conn.opened = true
        failures = 0
        failure = null
        const previous = conn.statuses.get(status.topic)
        conn.statuses.set(status.topic, status)
        if (firstOpen && missedChanges) {
          missedChanges = false
          conn.topics.forEach((t) => conn.refreshed.add(t))
          refreshData()
        } else if (status.mode === 'live' && (!conn.refreshed.has(status.topic) || (previous && previous.mode !== 'live'))) {
          // Changes before this stream reported the topic live (since the
          // views read it, or while it was starting or polled) were not
          // reported: refresh once.
          conn.refreshed.add(status.topic)
          refreshTopics([{ topic: status.topic, namespace: '' }])
        }
        publish()
      },
      onChange: (change) => {
        if (conn === current) refreshTopics([change])
      },
      onEnd: () => {
        if (conn === next) {
          next = null
          publish()
        } else if (conn === current) {
          current = null
          nextFailure = null
          missedChanges = true
          publish()
        } else {
          return // a stream this controller no longer uses
        }
        retry(ENDED_RECONNECT_MS)
      },
      onFailure: (error) => {
        if (conn === next) {
          // The open stream goes on; try the new topics again later
          // (never when the session is gone: the session guard signs out).
          next = null
          nextFailure = error
          if (!FINAL_CODES.has(error.code)) retry(error.status === 0 ? RECONNECT_MIN_MS : REFUSED_RETRY_MS)
          publish()
          return
        }
        if (conn !== current) return
        current = null
        nextFailure = null
        failure = error
        missedChanges = true
        publish()
        if (error.status === 0) {
          retry(Math.min(RECONNECT_MIN_MS * 2 ** failures, RECONNECT_MAX_MS))
          failures++
        } else if (!FINAL_CODES.has(error.code)) {
          retry(REFUSED_RETRY_MS)
        }
      },
    })
  }

  /** Opens a stream when the mounted views need topics the stream lacks. */
  const sync = () => {
    if (stopped) return
    if (retryTimer) {
      // The pending retry opens the stream; until then, say which views it lacks.
      publish()
      return
    }
    const { stream: topics, invalid } = topicPlan()
    for (const topic of invalid) {
      if (warned.has(topic)) continue
      warned.add(topic)
      console.warn(`KubeBench: "${topic}" is not a valid live-update topic (give a resource like pods or applications.argoproj.io); its views are refreshed on a timer`)
    }
    const target = next ?? current
    if (topics.length === 0) {
      close(next)
      close(current)
      next = current = null
      nextFailure = null
    } else if (!target || !topics.every((t) => target.topics.includes(t))) {
      open(topics)
    }
    publish()
  }

  const onTopics = () => {
    clearTimeout(settleTimer)
    settleTimer = setTimeout(sync, TOPICS_SETTLE_MS)
  }
  // Back online: reconnect now rather than at the end of the backoff.
  const onOnline = () => {
    if (failure?.status !== 0) return
    clearTimeout(retryTimer)
    retryTimer = undefined
    sync()
  }

  const unsubscribe = onWatchedTopicsChange(onTopics)
  window.addEventListener('online', onOnline)
  sync()

  return () => {
    stopped = true
    unsubscribe()
    window.removeEventListener('online', onOnline)
    clearTimeout(settleTimer)
    clearTimeout(retryTimer)
    close(next)
    close(current)
    next = current = null
  }
}
