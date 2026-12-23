import { isWatchableTopic } from '@/core/live/topics'
import { englishReason } from '@/core/reasons'
import { ApiError } from '../apiClient'
import type { LiveProvider } from '../providers'
import type { WatchHandlers, WatchStream } from '../streams'

/** Like the server: topics report `starting`, then `live` once "synced". */
const SYNC_LATENCY_MS = 150

/**
 * Live updates in mock mode. The mock dataset changes only through the
 * UI's own mutations, which refresh their views themselves, so the stream
 * reports every topic live and never a change. Like the server, it refuses
 * a stream with an invalid topic (`400`, `watch.invalid_topic`).
 */
function watch(topics: readonly string[], handlers: WatchHandlers): WatchStream {
  const invalid = topics.find((topic) => !isWatchableTopic(topic))
  if (invalid !== undefined) {
    const refused = setTimeout(() => {
      const params = { topic: invalid }
      handlers.onFailure(
        new ApiError(400, 'bad_request', englishReason('watch.invalid_topic', params), { reason: 'watch.invalid_topic', params }),
      )
    }, 0)
    return { close: () => clearTimeout(refused) }
  }
  // Handlers run asynchronously, as with a real stream.
  const opened = setTimeout(() => {
    for (const topic of topics) handlers.onStatus({ topic, mode: 'starting' })
  }, 0)
  const synced = setTimeout(() => {
    for (const topic of topics) handlers.onStatus({ topic, mode: 'live' })
  }, SYNC_LATENCY_MS)
  return {
    close: () => {
      clearTimeout(opened)
      clearTimeout(synced)
    },
  }
}

export function createMockLive(): LiveProvider {
  return { watch }
}
