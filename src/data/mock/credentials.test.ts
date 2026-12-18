import assert from 'node:assert/strict'
import { test } from 'node:test'
import { credentialFields, credentialPlaceholder, holdsCredentials, redactRevision } from './credentials.ts'

test('a Route and the build kinds hold credentials, other kinds none', () => {
  assert.ok(credentialFields('route.openshift.io/v1', 'Route'))
  assert.ok(credentialFields('build.openshift.io/v1', 'BuildConfig'))
  assert.ok(credentialFields('build.openshift.io/v1', 'Build'))
  assert.equal(credentialFields('example.com/v1', 'Route'), undefined)
  assert.equal(credentialFields('v1', 'ConfigMap'), undefined)
})

test('the first credential field holding a placeholder', () => {
  const route = credentialFields('route.openshift.io/v1', 'Route')!
  assert.equal(credentialPlaceholder(route, { spec: { tls: { key: '<1704 bytes, redacted>' } } }), 'spec.tls.key')
  assert.equal(credentialPlaceholder(route, { spec: { tls: { key: '-----BEGIN PRIVATE KEY-----' } } }), null)
  const bc = credentialFields('build.openshift.io/v1', 'BuildConfig')!
  const triggers = [{ type: 'ConfigChange' }, { type: 'Generic', generic: { secret: '<8 bytes, redacted>' } }]
  assert.equal(credentialPlaceholder(bc, { spec: { triggers } }), 'spec.triggers[1].generic.secret')
  assert.equal(credentialPlaceholder(bc, { metadata: { name: 'api' } }), null)
})

test('cloud-init data of the KubeVirt kinds is a credential, a Secret reference is not', () => {
  const vm = credentialFields('kubevirt.io/v1', 'VirtualMachine')!
  const volumes = [
    { name: 'disk', containerDisk: { image: 'fedora' } },
    { name: 'ci', cloudInitNoCloud: { userDataSecretRef: { name: 'ci' }, networkDataBase64: '<12 bytes, redacted>' } },
  ]
  assert.equal(credentialPlaceholder(vm, { spec: { template: { spec: { volumes } } } }), 'spec.template.spec.volumes[1].cloudInitNoCloud.networkDataBase64')
  assert.equal(credentialPlaceholder(vm, { spec: { template: { spec: { volumes: volumes.slice(0, 1) } } } }), null)
  const vmi = credentialFields('kubevirt.io/v1', 'VirtualMachineInstance')!
  assert.equal(credentialPlaceholder(vmi, { spec: { volumes: [{ cloudInitConfigDrive: { userData: '<9 bytes, redacted>' } }] } }), 'spec.volumes[0].cloudInitConfigDrive.userData')
  for (const [apiVersion, kind] of [
    ['kubevirt.io/v1', 'VirtualMachineInstanceReplicaSet'],
    ['pool.kubevirt.io/v1alpha1', 'VirtualMachinePool'],
    ['snapshot.kubevirt.io/v1beta1', 'VirtualMachineSnapshotContent'],
  ]) {
    assert.ok(credentialFields(apiVersion, kind), kind)
  }
  assert.equal(credentialPlaceholder(credentialFields('apps/v1', 'ControllerRevision')!, { data: '<redacted>' }), 'data')
  assert.equal(credentialFields('kubevirt.io/v1', 'VirtualMachineInstanceMigration'), undefined)
})

test('the passthrough refuses the resources that can hold credentials', () => {
  assert.ok(holdsCredentials('kubevirt.io', 'virtualmachines'))
  assert.ok(holdsCredentials('KubeVirt.io', 'VirtualMachineInstances'))
  assert.ok(holdsCredentials('apps', 'controllerrevisions'))
  assert.ok(holdsCredentials('route.openshift.io', 'routes'))
  assert.equal(holdsCredentials('cdi.kubevirt.io', 'datavolumes'), false)
  assert.equal(holdsCredentials('', 'controllerrevisions'), false)
  assert.equal(holdsCredentials('apps', 'deployments'), false)
})

test('a snapshot cannot write the embedded VM last-applied marker', () => {
  const fields = credentialFields('snapshot.kubevirt.io/v1beta1', 'VirtualMachineSnapshotContent')!
  const key = 'kubectl.kubernetes.io/last-applied-configuration'
  const virtualMachine = { metadata: { annotations: { [key]: '<redacted>' } } }
  assert.equal(credentialPlaceholder(fields, { spec: { source: { virtualMachine } } }), 'spec.source.virtualMachine.metadata.annotations.' + key)
})

test('revision patches refuse nested inline cloud-init markers without an owner', () => {
  const fields = credentialFields('apps/v1', 'ControllerRevision')!
  const volumes = [{ cloudInitConfigDrive: { networkDataBase64: '<redacted>' } }]
  assert.equal(credentialPlaceholder(fields, { data: { items: [{ volumes }] } }), 'data.items[0].volumes[0].cloudInitConfigDrive.networkDataBase64')
})

test('revision reads protect owners, embedded objects and orphaned templates', () => {
  const volumes = [{ cloudInitNoCloud: { userData: 'private' } }]
  for (const data of [
    { apiVersion: 'kubevirt.io/v1', kind: 'VirtualMachine' },
    { apiVersion: 'pool.kubevirt.io/v1alpha1', kind: 'VirtualMachinePool' },
    { templates: [{ spec: { volumes } }] },
  ]) {
    const revision = { apiVersion: 'apps/v1', kind: 'ControllerRevision', data }
    redactRevision(revision)
    assert.equal(revision.data, '<redacted>')
  }
  for (const [apiVersion, kind, sensitive] of [
    ['apps/v1', 'StatefulSet', false],
    ['apps/v1', 'DaemonSet', false],
    ['notkubevirt.io/v1', 'VirtualMachine', false],
    ['pool.kubevirt.io/v1alpha1', 'VirtualMachinePool', true],
  ] as const) {
    const data = { spec: { volumes: [{ emptyDir: {} }] } }
    const metadata = { ownerReferences: [{ apiVersion, kind }] }
    const revision = { apiVersion: 'apps/v1', kind: 'ControllerRevision', metadata, data }
    redactRevision(revision)
    assert.equal(revision.data, sensitive ? '<redacted>' : data)
  }
})
