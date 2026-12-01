import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { can, deniedCode, deniedReasonKey, type PermissionFacts } from './permissionRules.ts'

const admin: PermissionFacts = { role: 'admin', canRead: true, canWrite: true, canExec: true, isAdmin: true, readOnly: false }
const operator: PermissionFacts = { ...admin, role: 'operator', isAdmin: false }
const viewer: PermissionFacts = { ...operator, role: 'viewer', canWrite: false, canExec: false }
// On a read-only cluster nobody may write or exec, admins included.
const readOnlyAdmin: PermissionFacts = { ...admin, canWrite: false, canExec: false, readOnly: true }
// A user without access to the cluster.
const unassigned: PermissionFacts = { ...viewer, role: '', canRead: false }

describe('can', () => {
  it('read, held', () => {
    assert.equal(can('read', viewer), true)
  })

  it('read, not held', () => {
    assert.equal(can('read', unassigned), false)
  })

  it('write, held', () => {
    assert.equal(can('write', operator), true)
  })

  it('write, not held', () => {
    assert.equal(can('write', viewer), false)
  })

  it('exec, held', () => {
    assert.equal(can('exec', operator), true)
  })

  it('exec, not held', () => {
    assert.equal(can('exec', viewer), false)
  })

  it('admin, held', () => {
    assert.equal(can('admin', admin), true)
  })

  it('admin, not held', () => {
    assert.equal(can('admin', operator), false)
  })

  it('browse as an admin', () => {
    assert.equal(can('browse', admin), true)
  })

  it('browse as an operator on a read-only cluster', () => {
    assert.equal(can('browse', { ...operator, canWrite: false, canExec: false, readOnly: true }), true)
  })

  it('browse as a viewer', () => {
    assert.equal(can('browse', viewer), false)
  })

  it('browse as an operator who may not read', () => {
    assert.equal(can('browse', { ...operator, canRead: false }), false)
  })
})

describe('deniedReasonKey', () => {
  it('a held permission', () => {
    assert.equal(deniedReasonKey('exec', admin), null)
  })

  it('admin, not held', () => {
    assert.equal(deniedReasonKey('admin', operator), 'permissions.adminRequired')
  })

  it('browse as a viewer', () => {
    assert.equal(deniedReasonKey('browse', viewer), 'permissions.browseViewer')
  })

  it('browse as a viewer on a read-only cluster', () => {
    assert.equal(deniedReasonKey('browse', { ...viewer, readOnly: true }), 'permissions.browseViewer')
  })

  it('browse without access', () => {
    assert.equal(deniedReasonKey('browse', unassigned), 'permissions.notAllowed')
  })

  it('exec on a read-only cluster', () => {
    assert.equal(deniedReasonKey('exec', readOnlyAdmin), 'permissions.clusterReadOnly')
  })

  it('write as a viewer on a read-only cluster', () => {
    assert.equal(deniedReasonKey('write', { ...viewer, readOnly: true }), 'permissions.clusterReadOnly')
  })

  it('read without access on a read-only cluster', () => {
    assert.equal(deniedReasonKey('read', { ...unassigned, readOnly: true }), 'permissions.notAllowed')
  })

  it('exec as a viewer', () => {
    assert.equal(deniedReasonKey('exec', viewer), 'permissions.viewerRole')
  })

  it('write as an operator who may not write', () => {
    assert.equal(deniedReasonKey('write', { ...operator, canWrite: false }), 'permissions.notAllowed')
  })
})

describe('deniedCode', () => {
  it('a held permission', () => {
    assert.equal(deniedCode('exec', admin), null)
  })

  it('admin, not held', () => {
    assert.equal(deniedCode('admin', viewer), 'admin_required')
  })

  it('browse as a viewer', () => {
    assert.equal(deniedCode('browse', viewer), 'forbidden_role')
  })

  it('browse as a viewer on a read-only cluster: the role, not the cluster', () => {
    assert.equal(deniedCode('browse', { ...viewer, readOnly: true }), 'forbidden_role')
  })

  it('browse on a read-only cluster is held', () => {
    assert.equal(deniedCode('browse', readOnlyAdmin), null)
  })

  it('exec on a read-only cluster, as an admin', () => {
    assert.equal(deniedCode('exec', readOnlyAdmin), 'cluster_read_only')
  })

  it('write on a read-only cluster, as a viewer', () => {
    assert.equal(deniedCode('write', { ...viewer, readOnly: true }), 'cluster_read_only')
  })

  it('read without access on a read-only cluster', () => {
    assert.equal(deniedCode('read', { ...unassigned, readOnly: true }), 'forbidden_role')
  })

  it('exec as a viewer', () => {
    assert.equal(deniedCode('exec', viewer), 'forbidden_role')
  })
})
