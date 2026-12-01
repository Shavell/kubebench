import assert from 'node:assert/strict'
import { afterEach, beforeEach, describe, it } from 'node:test'
import type { CustomResource } from '../types.ts'
import { crds, customResources, scaleMockCustomResource } from './mockCrds.ts'

// scaleMockCustomResource changes the mock's objects: each test starts
// from the objects as the module defines them.
let initial: CustomResource[] = []
beforeEach(() => {
  initial = structuredClone(customResources)
})
afterEach(() => {
  customResources.splice(0, customResources.length, ...initial)
})

const named = (name: string) => customResources.find((r) => r.name === name)

const checkout: CustomResource = {
  name: 'shop-checkout', namespace: 'shop', crdName: 'rollouts.argoproj.io', status: 'Healthy', age: '40d', extra: { Desired: '3', Current: '3' }, replicas: 3,
}
const runners: CustomResource = {
  name: 'build-runners', crdName: 'runnerpools.ci.example.com', status: 'Ready', age: '21d', extra: { Desired: '4', Current: '4' }, replicas: 4,
}

describe('mock CRDs', () => {
  it('a namespaced CRD with a scale subresource', () => {
    assert.deepEqual(crds.find((c) => c.name === 'rollouts.argoproj.io')?.scale, {
      specReplicasPath: '.spec.replicas',
      statusReplicasPath: '.status.replicas',
      labelSelectorPath: '.status.selector',
    })
  })
  it('a cluster-scoped CRD with a scale subresource', () => {
    const pools = crds.find((c) => c.name === 'runnerpools.ci.example.com')
    assert.deepEqual([pools?.scope, pools?.scale], ['Cluster', { specReplicasPath: '.spec.replicas', statusReplicasPath: '.status.replicas' }])
  })
  it('a CRD without a scale subresource', () => {
    assert.equal(crds.find((c) => c.kind === 'Certificate')?.scale, undefined)
  })
  it('an object of a kind without a scale subresource', () => {
    assert.equal(named('shop-tls')?.replicas, undefined)
  })
})

describe('scaleMockCustomResource', () => {
  it('a namespaced custom resource', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1alpha1', 'Rollout', 'shop', 'shop-checkout', 5), 'scaled')
    assert.deepEqual(named('shop-checkout'), { ...checkout, extra: { Desired: '5', Current: '5' }, replicas: 5 })
  })
  it('zero replicas', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1alpha1', 'Rollout', 'shop', 'shop-checkout', 0), 'scaled')
    assert.deepEqual(named('shop-checkout'), { ...checkout, extra: { Desired: '0', Current: '0' }, replicas: 0 })
  })
  it('a cluster-scoped custom resource without a namespace', () => {
    assert.equal(scaleMockCustomResource('ci.example.com/v1', 'RunnerPool', '', 'build-runners', 6), 'scaled')
    assert.deepEqual(named('build-runners'), { ...runners, extra: { Desired: '6', Current: '6' }, replicas: 6 })
  })
  it('a cluster-scoped custom resource named with a namespace', () => {
    assert.equal(scaleMockCustomResource('ci.example.com/v1', 'RunnerPool', 'shop', 'build-runners', 6), 'scaled')
    assert.deepEqual(named('build-runners'), { ...runners, extra: { Desired: '6', Current: '6' }, replicas: 6 })
  })
  it('a version the CRD does not serve', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1', 'Rollout', 'shop', 'shop-checkout', 1), 'not_served')
    assert.deepEqual(named('shop-checkout'), checkout)
  })
  it('a kind no CRD serves', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1alpha1', 'Gadget', 'shop', 'shop-checkout', 1), 'not_served')
    assert.deepEqual(named('shop-checkout'), checkout)
  })
  it('a kind without a scale subresource', () => {
    assert.equal(scaleMockCustomResource('cert-manager.io/v1', 'Certificate', 'shop', 'shop-tls', 1), 'no_scale')
    assert.equal(named('shop-tls')?.replicas, undefined)
  })
  it('a namespaced custom resource without a namespace', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1alpha1', 'Rollout', '', 'shop-checkout', 1), 'no_namespace')
    assert.deepEqual(named('shop-checkout'), checkout)
  })
  it('a custom resource in another namespace', () => {
    assert.equal(scaleMockCustomResource('argoproj.io/v1alpha1', 'Rollout', 'default', 'shop-checkout', 1), 'not_found')
    assert.deepEqual(named('shop-checkout'), checkout)
  })
  it('a custom resource that does not exist', () => {
    assert.equal(scaleMockCustomResource('ci.example.com/v1', 'RunnerPool', '', 'ghost', 1), 'not_found')
    assert.deepEqual(named('build-runners'), runners)
  })
})
