import type { AdmissionBinding, AdmissionPolicy } from './types.ts'

/** Joins of the demo admission data, derived the way the backend derives them. */

const CONSTRAINTS = 'constraints.gatekeeper.sh'

/**
 * The policy of `group`/`resource` named `name`; a namespaced one
 * (a Kyverno Policy) only in `namespace`.
 */
export function findPolicy(policies: AdmissionPolicy[], group: string, resource: string, name: string, namespace?: string): AdmissionPolicy | undefined {
  return policies.find((x) => x.group === group && x.resource === resource && x.name === name && (!x.namespace || x.namespace === namespace))
}

/** The bindings of a native policy: of its engine, naming it. */
export function bindingsOf(bindings: AdmissionBinding[], p: AdmissionPolicy): AdmissionBinding[] {
  return bindings.filter((b) => p.engine === b.engine && b.policy === p.name)
}

/** The constraints of a ConstraintTemplate: of the kind it defines; none for any other policy. */
export function constraintsOf(policies: AdmissionPolicy[], p: AdmissionPolicy): AdmissionPolicy[] {
  return p.resource === 'constrainttemplates' ? policies.filter((c) => c.group === CONSTRAINTS && p.targets.includes(c.kind)) : []
}
