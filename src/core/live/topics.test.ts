import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { it } from 'node:test'
import { isInternalTopic, isValidTopic, isWatchableTopic } from './topics.ts'

interface Vector {
  topic: string
  resource: boolean
  internal: boolean
}

// The server's own test checks the same vectors (backend/internal/watch/topic_vectors_test.go).
const vectors = (
  JSON.parse(readFileSync(new URL('../../../backend/internal/watch/testdata/topics.json', import.meta.url), 'utf8')) as {
    topics: Vector[]
  }
).topics

it('accepts the topics the server accepts', () => {
  assert.ok(vectors.length > 0)
  for (const v of vectors) {
    assert.equal(isValidTopic(v.topic), v.resource, `isValidTopic(${JSON.stringify(v.topic)})`)
    assert.equal(isInternalTopic(v.topic), v.internal, `isInternalTopic(${JSON.stringify(v.topic)})`)
    assert.equal(isWatchableTopic(v.topic), v.resource || v.internal, `isWatchableTopic(${JSON.stringify(v.topic)})`)
  }
})
