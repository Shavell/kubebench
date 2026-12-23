/**
 * The watch topics the server accepts (design §7.10), mirroring
 * backend/internal/watch: a resource topic (`watch.ValidTopic`) or a
 * KubeBench-internal topic (`watch.IsInternalTopic`). Both sides are
 * tested against backend/internal/watch/testdata/topics.json.
 */

/** The longest resource topic: a resource name and a DNS subdomain group (watch.MaxTopicLength). */
export const MAX_TOPIC_LENGTH = 317

const RESOURCE_TOPIC = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$/
const INTERNAL_TOPIC = /^kubebench:[a-z0-9]([-a-z0-9]{0,38}[a-z0-9])?$/

/** `<resource>` or `<resource>.<group>`, in lower case, like kubectl's resource arguments. */
export function isValidTopic(topic: string): boolean {
  return topic.length <= MAX_TOPIC_LENGTH && RESOURCE_TOPIC.test(topic)
}

/** `kubebench:<name>`, the name like a plugin id: KubeBench's own data. */
export function isInternalTopic(topic: string): boolean {
  return INTERNAL_TOPIC.test(topic)
}

/** A topic a live-update stream may subscribe to; the server refuses a whole stream with any other. */
export function isWatchableTopic(topic: string): boolean {
  return isValidTopic(topic) || isInternalTopic(topic)
}
