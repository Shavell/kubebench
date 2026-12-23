import { afterEach, expect, it, vi } from 'vitest'
import { createMockLive } from './mockWatch'

afterEach(() => vi.useRealTimers())

function handlers() {
  return { onStatus: vi.fn(), onChange: vi.fn(), onEnd: vi.fn(), onFailure: vi.fn() }
}

it('reports every topic starting, then live', () => {
  vi.useFakeTimers()
  const h = handlers()
  createMockLive().watch(['pods', 'kubebench:notes'], h)
  vi.advanceTimersByTime(1000)
  expect(h.onStatus.mock.calls.map(([s]) => `${s.topic}:${s.mode}`)).toEqual([
    'pods:starting',
    'kubebench:notes:starting',
    'pods:live',
    'kubebench:notes:live',
  ])
  expect(h.onFailure).not.toHaveBeenCalled()
})

it('refuses a stream with an invalid topic, like the server', () => {
  vi.useFakeTimers()
  const h = handlers()
  createMockLive().watch(['pods', 'Pods'], h)
  vi.advanceTimersByTime(1000)
  expect(h.onStatus).not.toHaveBeenCalled()
  expect(h.onFailure).toHaveBeenCalledOnce()
  expect(h.onFailure.mock.calls[0][0]).toMatchObject({ status: 400, code: 'bad_request', reason: 'watch.invalid_topic', params: { topic: 'Pods' } })
})

it('reports nothing after close', () => {
  vi.useFakeTimers()
  const h = handlers()
  createMockLive().watch(['Pods'], h).close()
  vi.advanceTimersByTime(1000)
  expect(h.onFailure).not.toHaveBeenCalled()
})
