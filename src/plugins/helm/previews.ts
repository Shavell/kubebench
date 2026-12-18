/**
 * A dry run's result with the exact inputs it was made for. A preview may be
 * shown, and trusted, only while the inputs on screen still equal those: the
 * answer of a dry run that was running while the user edited arrives for
 * inputs that are gone. Free of imports, so that `node --test` can load it.
 */
export interface Preview<I, R> {
  inputs: I
  result: R
}

/** Deep equality of plain JSON-like data; key order does not matter. */
export function sameInputs(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false
  if (Array.isArray(a) !== Array.isArray(b)) return false
  const keysA = Object.keys(a).filter((k) => (a as Record<string, unknown>)[k] !== undefined)
  const keysB = Object.keys(b).filter((k) => (b as Record<string, unknown>)[k] !== undefined)
  return keysA.length === keysB.length && keysA.every((k) => sameInputs((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]))
}

/** The preview made for `current`, or null when there is none or it was made for other inputs. */
export function previewFor<I, R>(preview: Preview<I, R> | null | undefined, current: I): Preview<I, R> | null {
  return preview && sameInputs(preview.inputs, current) ? preview : null
}
