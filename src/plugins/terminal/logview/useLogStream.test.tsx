import { act } from '@testing-library/react'
import { useEffect } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/data/apiClient'
import type { LogStreamHandlers, LogStreamRequest } from '@/data/streams'
import { renderWithApp } from '@/test/render'
import { useLogStream, type LogStreamState } from './useLogStream'

let state: LogStreamState
const observe = (s: LogStreamState) => {
  state = s
}
function Harness({ onState }: { onState: (s: LogStreamState) => void }) {
  const s = useLogStream({ namespace: 'shop', pod: 'web-1' })
  useEffect(() => onState(s))
  return null
}

/** Animation frames run only when the test says so, as in a hidden tab. */
let frames: FrameRequestCallback[] = []
const runFrames = () =>
  act(() => {
    const queued = frames
    frames = []
    for (const frame of queued) frame(0)
  })

let streams: { request: LogStreamRequest; handlers: LogStreamHandlers }[] = []
const open = () => {
  renderWithApp(<Harness onState={observe} />, {
    providers: {
      cluster: {
        streamLogs: (request, handlers) => {
          streams.push({ request, handlers })
          return { close: () => {} }
        },
      },
    },
  })
  const { handlers } = streams.at(-1)!
  act(() => handlers.onOpen(['web-1/app'], 1))
  return handlers
}
const texts = () => state.entries.map((e) => e.text)

beforeEach(() => {
  frames = []
  streams = []
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => frames.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {})
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('useLogStream', () => {
  it('keeps the view within a character budget, also for lines that waited for a frame', () => {
    const handlers = open()
    const long = 'x'.repeat(64 * 1024)
    act(() => {
      for (let i = 0; i < 300; i++) handlers.onLine(`2026-12-23T10:00:00Z ${i} ${long}`)
    })
    runFrames()
    const chars = state.entries.reduce((sum, e) => sum + e.text.length + (e.ts?.length ?? 0), 0)
    expect(state.entries.length).toBeLessThan(300)
    expect(chars).toBeLessThanOrEqual(16 * 1024 * 1024)
    // The newest lines are the ones kept.
    expect(texts().at(-1)?.startsWith('299 ')).toBe(true)
  })

  it('clears the lines still waiting for a frame too', () => {
    const handlers = open()
    act(() => {
      handlers.onLine('2026-12-23T10:00:00Z before')
      state.clear()
    })
    runFrames()
    expect(state.entries).toEqual([])
    act(() => handlers.onLine('2026-12-23T10:00:01Z after'))
    runFrames()
    expect(texts()).toEqual(['after'])
  })

  it('drops the lines a resumed stream repeats and keeps counting entries', () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    const first = open()
    act(() => {
      first.onLine('2026-12-23T10:00:00Z one')
      first.onLine('2026-12-23T10:00:01Z two')
    })
    runFrames()
    act(() => first.onFailure(new ApiError(0, 'network', 'connection lost')))
    act(() => vi.advanceTimersByTime(1000))
    const resumed = streams.at(-1)!
    expect(resumed.request.sinceSeconds).toBeGreaterThan(0)
    act(() => {
      resumed.handlers.onOpen(['web-1/app'], 1)
      resumed.handlers.onLine('2026-12-23T10:00:00Z one')
      resumed.handlers.onLine('2026-12-23T10:00:01Z two')
      resumed.handlers.onLine('2026-12-23T10:00:02Z three')
    })
    runFrames()
    expect(texts()).toEqual(['one', 'two', 'logs.notice.resumed', 'three'])
    const seqs = state.entries.map((e) => e.seq)
    expect(seqs).toEqual([...seqs].sort((a, b) => a - b))
    expect(new Set(seqs).size).toBe(seqs.length)
  })
})
