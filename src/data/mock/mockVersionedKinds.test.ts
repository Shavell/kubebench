import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { ClusterPlatform } from '../types.ts'
import { minorOf, notServedParams, VERSIONED } from './mockVersionedKinds.ts'

// Only the version is read.
const at = (version: string) => ({ version }) as ClusterPlatform

describe('minorOf', () => {
  it('a version with a distribution suffix', () => {
    assert.equal(minorOf(at('v1.35.5+k3s1')), 35)
  })
  it('a version without the v', () => {
    assert.equal(minorOf(at('1.34.0')), 34)
  })
  it('a major version other than 1', () => {
    assert.equal(minorOf(at('v2.0.0')), null)
  })
  it('a version that is not a number', () => {
    assert.equal(minorOf(at('v1.x')), null)
  })
  it('an empty version', () => {
    assert.equal(minorOf(at('')), null)
  })
  it('no platform', () => {
    assert.equal(minorOf(undefined), null)
  })
})

describe('notServedParams', () => {
  it('a DRA kind one minor version before it is served', () => {
    assert.deepEqual(notServedParams('resourceclaims', at('v1.33.4')), {
      kind: 'ResourceClaim',
      group: 'resource.k8s.io',
      versions: 'v1, v1beta2, v1beta1',
    })
  })
  it('a DRA kind at the version it is first served', () => {
    assert.equal(notServedParams('resourceclaims', at('v1.34.0')), null)
  })
  it('a DRA kind after the version it is first served', () => {
    assert.equal(notServedParams('resourceclaims', at('v1.35.0')), null)
  })
  it('MutatingAdmissionPolicy one minor version before it is served', () => {
    assert.deepEqual(notServedParams('mutatingadmissionpolicies', at('v1.35.5+k3s1')), {
      kind: 'MutatingAdmissionPolicy',
      group: 'admissionregistration.k8s.io',
      versions: 'v1, v1beta1, v1alpha1',
    })
  })
  it('MutatingAdmissionPolicy at the version it is first served', () => {
    assert.equal(notServedParams('mutatingadmissionpolicies', at('v1.36.0')), null)
  })
  it('a kind of every release', () => {
    assert.equal(notServedParams('configmaps', at('v1.20.0')), null)
  })
  it('a cluster of unknown version', () => {
    assert.equal(notServedParams('resourceclaims', null), null)
  })
})

describe('VERSIONED', () => {
  it('lists the versioned kinds of the backend catalog', () => {
    assert.deepEqual(Object.keys(VERSIONED).sort(), [
      'deviceclasses',
      'mutatingadmissionpolicies',
      'mutatingadmissionpolicybindings',
      'resourceclaims',
      'resourceclaimtemplates',
      'resourceslices',
      'volumeattributesclasses',
    ])
  })
})
