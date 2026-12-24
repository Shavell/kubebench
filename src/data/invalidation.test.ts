import assert from 'node:assert/strict'
import { afterEach, beforeEach, describe, it, mock } from 'node:test'
import { MAX_GAP_MS, refreshData, refreshTopics, registerQuery, type QueryHandle } from './invalidation.ts'

const PODS = [{ topic: 'pods', namespace: 'shop' }]

/** A query whose reads take `readMs` (0 = they end at once). */
function query(readMs = 0) {
  const q = { runs: [] as number[], handle: null as unknown as QueryHandle }
  q.handle = registerQuery({ topics: ['pods'], namespace: 'shop' }, () => {
    q.runs.push(Date.now())
    q.handle.begin()
    if (readMs === 0) q.handle.end()
    else setTimeout(() => q.handle.end(), readMs)
  })
  return q
}

describe('invalidation pacing', () => {
  beforeEach(() => mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 1_000_000 }))
  afterEach(() => mock.timers.reset())

  it('refreshes at once when changes are rare', () => {
    const q = query()
    refreshTopics(PODS)
    mock.timers.tick(30_000)
    refreshTopics(PODS)
    assert.equal(q.runs.length, 2)
    q.handle.unregister()
  })

  it('backs off while changes are continuous and keeps the last one', () => {
    const q = query()
    for (let t = 0; t < 60_000; t += 500) {
      refreshTopics(PODS)
      mock.timers.tick(500)
    }
    const lastChange = Date.now() - 500
    for (let t = 0; t < MAX_GAP_MS; t += 100) mock.timers.tick(100)
    // 120 changes in a minute: at most one refresh per MAX_GAP_MS after the first few.
    assert.ok(q.runs.length <= 60_000 / MAX_GAP_MS + 5, `${q.runs.length} refreshes`)
    assert.ok(q.runs.length >= 60_000 / MAX_GAP_MS - 2, `${q.runs.length} refreshes`)
    assert.ok(q.runs.at(-1)! >= lastChange, 'the last change was refreshed')
    for (let i = 1; i < q.runs.length; i++) assert.ok(q.runs[i] - q.runs[i - 1] <= MAX_GAP_MS)
    q.handle.unregister()
  })

  it('never overlaps a running read', () => {
    const q = query(3_000)
    refreshTopics(PODS)
    for (let i = 0; i < 5; i++) {
      mock.timers.tick(500)
      refreshTopics(PODS)
    }
    assert.equal(q.runs.length, 1)
    mock.timers.tick(500) // the read ends at 3 s
    mock.timers.tick(MAX_GAP_MS)
    assert.equal(q.runs.length, 2, 'one more refresh for the changes during the read')
    q.handle.unregister()
  })

  it('marks hidden queries stale and refreshes them once when shown', () => {
    const q = query()
    q.handle.setActive(false)
    for (let i = 0; i < 10; i++) {
      refreshTopics(PODS)
      refreshData()
      mock.timers.tick(1_000)
    }
    assert.equal(q.runs.length, 0)
    q.handle.setActive(true)
    assert.equal(q.runs.length, 1)
    q.handle.setActive(false)
    q.handle.setActive(true)
    assert.equal(q.runs.length, 1, 'nothing missed, nothing to refresh')
    q.handle.unregister()
  })

  it('refreshes visible queries at once after a change the UI made', () => {
    const q = query()
    for (let i = 0; i < 6; i++) {
      refreshTopics(PODS)
      mock.timers.tick(100)
    }
    const before = q.runs.length
    refreshData()
    assert.equal(q.runs.length, before + 1)
    q.handle.unregister()
  })

  it('ignores other topics and namespaces', () => {
    const q = query()
    refreshTopics([{ topic: 'pods', namespace: 'blog' }, { topic: 'services', namespace: 'shop' }])
    assert.equal(q.runs.length, 0)
    refreshTopics([{ topic: 'pods', namespace: '' }])
    assert.equal(q.runs.length, 1)
    q.handle.unregister()
  })

  it('reads once on showing after a waiting refresh was dropped by hiding', () => {
    const q = query()
    refreshTopics(PODS) // runs at once
    refreshTopics(PODS) // within a burst: runs, the next one waits
    refreshTopics(PODS) // waits on a timer
    assert.equal(q.runs.length, 2)
    q.handle.setActive(false)
    mock.timers.tick(30_000)
    assert.equal(q.runs.length, 2)
    q.handle.setActive(true)
    assert.equal(q.runs.length, 3, 'the dropped refresh is read when shown')
    q.handle.unregister()
  })

  it('reads once on showing after the document was hidden while a refresh waited', () => {
    const doc = globalThis as { document?: unknown }
    const q = query()
    refreshTopics(PODS)
    refreshTopics(PODS)
    refreshTopics(PODS) // waits on a timer
    assert.equal(q.runs.length, 2)
    doc.document = { visibilityState: 'hidden' }
    try {
      mock.timers.tick(30_000)
      assert.equal(q.runs.length, 2)
      doc.document = { visibilityState: 'visible' }
      q.handle.setActive(false)
      q.handle.setActive(true)
      assert.equal(q.runs.length, 3)
    } finally {
      delete doc.document
      q.handle.unregister()
    }
  })

  it('keeps the live refreshes of a query with minGapMs that far apart', () => {
    const SECRETS = [{ topic: 'secrets', namespace: 'shop' }]
    const runs: number[] = []
    const handle: QueryHandle = registerQuery({ topics: ['secrets'], minGapMs: 15_000 }, () => {
      runs.push(Date.now())
      handle.begin()
      handle.end()
    })
    refreshTopics(SECRETS)
    assert.equal(runs.length, 1, 'the first change refreshes at once')
    for (let t = 0; t < 60_000; t += 1_000) {
      refreshTopics(SECRETS)
      mock.timers.tick(1_000)
    }
    const lastChange = Date.now() - 1_000
    mock.timers.tick(15_000)
    for (let i = 1; i < runs.length; i++) assert.ok(runs[i] - runs[i - 1] >= 15_000, `refreshes ${runs[i] - runs[i - 1]} ms apart`)
    assert.ok(runs.length <= 60_000 / 15_000 + 2, `${runs.length} refreshes`)
    assert.ok(runs.at(-1)! >= lastChange, 'the last change was refreshed')
    // A live change right after a refresh waits; a change the UI made does not.
    const before = runs.length
    refreshTopics(SECRETS)
    refreshTopics(SECRETS)
    assert.equal(runs.length, before + 1)
    refreshData()
    assert.equal(runs.length, before + 2)
    handle.unregister()
  })

  it('does not start a second read when shown while one is running', () => {
    const q = query(3_000)
    q.handle.setActive(false)
    refreshTopics(PODS) // stale
    q.handle.setActive(true) // starts a read
    assert.equal(q.runs.length, 1)
    q.handle.setActive(false)
    refreshTopics(PODS)
    q.handle.setActive(true) // a read is running
    assert.equal(q.runs.length, 1)
    mock.timers.tick(3_000)
    mock.timers.tick(MAX_GAP_MS)
    assert.equal(q.runs.length, 2, 'one more read after the first ended')
    q.handle.unregister()
  })
})
