import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { bindingsOf, constraintsOf, findPolicy } from './mockJoin.ts'
import type { AdmissionBinding, AdmissionPolicy } from './types.ts'

const policy = (p: Partial<AdmissionPolicy>): AdmissionPolicy => ({
  engine: 'kyverno', group: 'kyverno.io', resource: 'clusterpolicies', kind: 'ClusterPolicy', apiVersion: 'kyverno.io/v1',
  namespace: '', name: 'require-team', status: 'Ready', message: '', actions: [], rules: 1, targets: [],
  bindings: null, violations: null, constraints: null, age: '1d', ...p,
})

const binding = (b: Partial<AdmissionBinding>): AdmissionBinding => ({
  engine: 'vap', resource: 'validatingadmissionpolicybindings', kind: 'ValidatingAdmissionPolicyBinding',
  apiVersion: 'admissionregistration.k8s.io/v1', name: 'limit-prod', policy: 'limit', actions: ['Deny'],
  paramRef: '', scoped: false, age: '1d', ...b,
})

describe('findPolicy', () => {
  const cluster = policy({})
  const local = policy({ resource: 'policies', kind: 'Policy', namespace: 'shop', name: 'local' })
  const policies = [cluster, local]

  it('a cluster-scoped policy', () => {
    assert.deepEqual(findPolicy(policies, 'kyverno.io', 'clusterpolicies', 'require-team'), cluster)
  })

  it('a cluster-scoped policy asked for with a namespace', () => {
    assert.deepEqual(findPolicy(policies, 'kyverno.io', 'clusterpolicies', 'require-team', 'shop'), cluster)
  })

  it('a namespaced policy in its namespace', () => {
    assert.deepEqual(findPolicy(policies, 'kyverno.io', 'policies', 'local', 'shop'), local)
  })

  it('a namespaced policy in another namespace', () => {
    assert.equal(findPolicy(policies, 'kyverno.io', 'policies', 'local', 'infra'), undefined)
  })

  it('a name of another resource', () => {
    assert.equal(findPolicy(policies, 'kyverno.io', 'policies', 'require-team'), undefined)
  })
})

describe('bindingsOf', () => {
  const limit = policy({ engine: 'vap', group: 'admissionregistration.k8s.io', resource: 'validatingadmissionpolicies', name: 'limit' })

  it('bindings of the policy, of another policy and of another engine', () => {
    const bindings = [binding({}), binding({ name: 'other', policy: 'other' }), binding({ name: 'map', engine: 'map' })]
    assert.deepEqual(bindingsOf(bindings, limit), [binding({})])
  })

  it('no bindings', () => {
    assert.deepEqual(bindingsOf([], limit), [])
  })
})

describe('constraintsOf', () => {
  const template = policy({ engine: 'gatekeeper', group: 'templates.gatekeeper.sh', resource: 'constrainttemplates', kind: 'ConstraintTemplate', name: 'k8srequiredlabels', targets: ['K8sRequiredLabels'] })
  const owner = policy({ engine: 'gatekeeper', group: 'constraints.gatekeeper.sh', resource: 'k8srequiredlabels', kind: 'K8sRequiredLabels', name: 'owner' })
  const repos = policy({ engine: 'gatekeeper', group: 'constraints.gatekeeper.sh', resource: 'k8sallowedrepos', kind: 'K8sAllowedRepos', name: 'repos' })

  it('a template with a constraint of its kind and one of another', () => {
    assert.deepEqual(constraintsOf([template, owner, repos], template), [owner])
  })

  it('a policy that is not a template', () => {
    assert.deepEqual(constraintsOf([template, owner], owner), [])
  })
})
