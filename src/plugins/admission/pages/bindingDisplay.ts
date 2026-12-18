import type { AdmissionBinding } from '../data/types.ts'

/** How a policy detail presents its bindings. */
export type BindingDisplay =
  | { kind: 'unknown'; count: null }
  | { kind: 'empty'; count: 0 }
  | { kind: 'list'; count: number }

/** Unknown when the bindings could not be read, empty when none match, otherwise the list. */
export function bindingDisplay(bindings: number | null, bindingList: readonly AdmissionBinding[]): BindingDisplay {
  if (bindings === null) return { kind: 'unknown', count: null }
  if (bindingList.length === 0) return { kind: 'empty', count: 0 }
  return { kind: 'list', count: bindingList.length }
}
