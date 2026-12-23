import type { LogEntry } from './logLine.ts'

/** How much a log view keeps; the oldest entries are dropped beyond either limit. */
export interface LogLimits {
  lines: number
  /** Characters of text, source and timestamp (UTF-16: two bytes each). */
  chars: number
}

/** 10,000 lines, and about 32 MB of text however long the lines are. */
export const LOG_LIMITS: LogLimits = { lines: 10_000, chars: 16 * 1024 * 1024 }

/** The characters an entry holds. */
export const entryChars = (e: LogEntry): number => e.text.length + (e.source?.length ?? 0) + (e.ts?.length ?? 0)

/** The entries of a view and how many characters they hold. */
export interface LogBuffer {
  readonly entries: LogEntry[]
  readonly chars: number
}

export const EMPTY_LOG_BUFFER: LogBuffer = { entries: [], chars: 0 }

/**
 * buffer followed by batch, without the oldest entries while over limits.
 * The entries to drop are counted first, so the result is one copy.
 */
export function appendEntries(buffer: LogBuffer, batch: readonly LogEntry[], limits: LogLimits = LOG_LIMITS): LogBuffer {
  if (batch.length === 0) return buffer
  const kept = buffer.entries
  const total = kept.length + batch.length
  const at = (i: number) => (i < kept.length ? kept[i] : batch[i - kept.length])
  let chars = buffer.chars
  for (const e of batch) chars += entryChars(e)
  let drop = 0
  while (drop < total && (total - drop > limits.lines || chars > limits.chars)) chars -= entryChars(at(drop++))
  const entries = new Array<LogEntry>(total - drop)
  for (let i = drop; i < total; i++) entries[i - drop] = at(i)
  return { entries, chars }
}

/**
 * Entries waiting for the next frame, held to the same limits: a hidden
 * tab gets no animation frames while its stream goes on. Dropping from
 * the front only moves `head`; the array is compacted now and then.
 */
export interface PendingEntries {
  items: LogEntry[]
  head: number
  chars: number
}

export const emptyPending = (): PendingEntries => ({ items: [], head: 0, chars: 0 })

export function pushPending(pending: PendingEntries, entry: LogEntry, limits: LogLimits = LOG_LIMITS): void {
  pending.items.push(entry)
  pending.chars += entryChars(entry)
  while (pending.head < pending.items.length && (pending.items.length - pending.head > limits.lines || pending.chars > limits.chars)) {
    pending.chars -= entryChars(pending.items[pending.head++])
  }
  if (pending.head > 1024 && pending.head * 2 > pending.items.length) {
    pending.items = pending.items.slice(pending.head)
    pending.head = 0
  }
}

/** The waiting entries, oldest first; pending is empty afterwards. */
export function takePending(pending: PendingEntries): LogEntry[] {
  const out = pending.head ? pending.items.slice(pending.head) : pending.items
  pending.items = []
  pending.head = 0
  pending.chars = 0
  return out
}
