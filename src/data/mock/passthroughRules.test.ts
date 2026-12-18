import assert from 'node:assert/strict'
import { test } from 'node:test'
import { passthroughRefusal } from './passthroughRules.ts'

const reasonOf = (path: string) => passthroughRefusal(path)?.reason ?? null

test('the mock passthrough refuses what the backend refuses', () => {
  assert.equal(reasonOf('/api/v1/namespaces/vms/secrets'), 'passthrough.no_secrets')
  assert.equal(reasonOf('/apis/kubevirt.io/v1/namespaces/vms/virtualmachines/fedora'), 'passthrough.credentials')
  assert.equal(reasonOf('/apis/apps/v1/namespaces/vms/controllerrevisions'), 'passthrough.credentials')
  assert.equal(reasonOf('/api/v1/namespaces/default/pods/web-1/exec'), 'passthrough.subresource')
  assert.equal(reasonOf('/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/vnc/screenshot'), 'passthrough.subresource')
})

test('KubeVirt aggregated API: only discovery and plain reads pass', () => {
  for (const path of [
    '/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/expand-spec',
    '/apis/Subresources.KubeVirt.io/v1/namespaces/vms/virtualmachines/fedora/Expand-Spec',
    '/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/sev/fetchcertchain',
    '/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/start',
    '/apis/subresources.kubevirt.io/v1/namespaces/vms/expand-vm-spec',
    '/apis/example.com/v1/namespaces/vms/widgets/a/expand-spec',
  ]) {
    assert.equal(reasonOf(path), 'passthrough.subresource', path)
  }
  assert.deepEqual(passthroughRefusal('/apis/subresources.kubevirt.io/v1/namespaces/vms/expand-vm-spec')?.params, {
    subresource: 'expand-vm-spec',
  })
  for (const path of [
    '/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/guestosinfo',
    '/apis/subresources.kubevirt.io/v1/version',
    '/apis/subresources.kubevirt.io/v1/guestfs',
    '/apis/subresources.kubevirt.io/v1',
    '/apis/cdi.kubevirt.io/v1beta1/namespaces/vms/datavolumes',
    '/api/v1/namespaces/vms/pods',
  ]) {
    assert.equal(reasonOf(path), null, path)
  }
})
