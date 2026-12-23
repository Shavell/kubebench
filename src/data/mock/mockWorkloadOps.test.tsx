import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../apiClient'
import { deployments, pods } from './mockCluster'
import { customResources } from './mockCrds'
import { genericMock } from './mockGeneric'
import { createMockWorkloadOps } from './mockWorkloadOps'

const ops = createMockWorkloadOps()

const state = () => structuredClone({ deployments, pods, genericMock, customResources })

let initial: ReturnType<typeof state>

beforeEach(() => {
  initial = state()
})

afterEach(() => {
  vi.useRealTimers()
  deployments.splice(0, deployments.length, ...initial.deployments)
  pods.splice(0, pods.length, ...initial.pods)
  customResources.splice(0, customResources.length, ...initial.customResources)
  for (const key of Object.keys(genericMock)) delete genericMock[key]
  for (const [key, value] of Object.entries(initial.genericMock)) genericMock[key] = value
})

async function scaleWithFakeTimers(
  kind: string,
  namespace: string,
  name: string,
  replicas: number,
  apiVersion?: string,
): Promise<void> {
  vi.useFakeTimers()
  const call = ops.scaleWorkload(kind, namespace, name, replicas, apiVersion)
  const settled = call.then(
    () => ({ ok: true as const }),
    (error: unknown) => ({ ok: false as const, error }),
  )
  await vi.runAllTimersAsync()
  const result = await settled
  if (!result.ok) throw result.error
}

async function expectScaleError(
  args: [kind: string, namespace: string, name: string, replicas: number, apiVersion?: string, expectedReplicas?: number],
  expected: { status: number; code: string; reason?: string; params?: Record<string, string> },
): Promise<void> {
  vi.useFakeTimers()
  const call = ops.scaleWorkload(...args)
  const settled = call.then(
    () => ({ ok: true as const }),
    (error: unknown) => ({ ok: false as const, error }),
  )
  await vi.runAllTimersAsync()
  const result = await settled
  expect(result.ok).toBe(false)
  if (result.ok) return
  expect(result.error).toBeInstanceOf(ApiError)
  expect(result.error).toMatchObject(expected)
}

describe('mock workload scaling', () => {
  describe('missing namespace for built-in apps/v1 workloads', () => {
    it.each([
      ['Deployment', 'shop-frontend'],
      ['StatefulSet', 'shop-postgres'],
      ['ReplicaSet', 'shop-frontend-745bd7c77b'],
    ])('rejects a %s without a namespace', async (kind, name) => {
      const before = state()
      for (const apiVersion of ['apps/v1', undefined]) {
        await expectScaleError([kind, '', name, 2, apiVersion], {
          status: 400,
          code: 'bad_request',
          reason: 'resource.namespaced_kind',
          params: { kind },
        })
      }
      expect(state()).toEqual(before)
    })
  })

  describe('valid scaling', () => {
    it.each([
      ['Deployment', 'shop', 'shop-frontend', 2],
      ['StatefulSet', 'shop', 'shop-postgres', 2],
      ['ReplicaSet', 'shop', 'shop-frontend-745bd7c77b', 2],
    ])('scales a %s in its namespace', async (kind, namespace, name, replicas) => {
      await scaleWithFakeTimers(kind, namespace, name, replicas, 'apps/v1')
      if (kind === 'Deployment') {
        expect(deployments.find((d) => d.namespace === namespace && d.name === name)).toMatchObject({
          replicas,
          upToDate: replicas,
        })
      } else {
        const key = kind === 'StatefulSet' ? 'statefulsets' : 'replicasets'
        const object = genericMock[key].find(
          (o) => o.metadata?.namespace === namespace && o.metadata?.name === name,
        )
        expect(object?.spec).toMatchObject({ replicas })
        expect(object?.status).toMatchObject({ replicas, readyReplicas: replicas })
      }
    })

    it('scales a namespaced custom resource in its namespace', async () => {
      await scaleWithFakeTimers('Rollout', 'shop', 'shop-checkout', 5, 'argoproj.io/v1alpha1')
      expect(customResources.find((r) => r.name === 'shop-checkout')).toMatchObject({
        replicas: 5,
        extra: { Desired: '5', Current: '5' },
      })
    })

    it('scales a cluster-scoped custom resource without a namespace', async () => {
      await scaleWithFakeTimers('RunnerPool', '', 'build-runners', 6, 'ci.example.com/v1')
      expect(customResources.find((r) => r.name === 'build-runners')).toMatchObject({
        replicas: 6,
        extra: { Desired: '6', Current: '6' },
      })
    })
  })

  describe('objects that do not exist in the given namespace', () => {
    it.each([
      ['Deployment', 'shop-frontend'],
      ['StatefulSet', 'shop-postgres'],
      ['ReplicaSet', 'shop-frontend-745bd7c77b'],
    ])('returns not found for a %s in another namespace', async (kind, name) => {
      const before = state()
      await expectScaleError([kind, 'default', name, 2, 'apps/v1'], {
        status: 404,
        code: 'kubernetes',
        reason: undefined,
        params: undefined,
      })
      expect(state()).toEqual(before)
    })
  })

  describe('an expected replica count', () => {
    it('scales when the object still has it', async () => {
      const current = deployments.find((d) => d.name === 'shop-frontend')!.replicas
      vi.useFakeTimers()
      const call = ops.scaleWorkload('Deployment', 'shop', 'shop-frontend', current + 1, undefined, current)
      await vi.runAllTimersAsync()
      await call
      expect(deployments.find((d) => d.name === 'shop-frontend')?.replicas).toBe(current + 1)
    })

    it.each([
      ['Deployment', 'shop', 'shop-frontend', undefined],
      ['StatefulSet', 'shop', 'shop-postgres', 'apps/v1'],
      ['Rollout', 'shop', 'shop-checkout', 'argoproj.io/v1alpha1'],
    ])('refuses a %s whose count changed, without changing it', async (kind, namespace, name, apiVersion) => {
      const before = state()
      await expectScaleError([kind, namespace, name, 7, apiVersion, 42], {
        status: 409,
        code: 'conflict',
        reason: 'workload.scale_changed',
      })
      expect(state()).toEqual(before)
    })
  })

  describe('rejected input', () => {
    it('rejects negative replicas before checking the namespace', async () => {
      const before = state()
      await expectScaleError(['Deployment', '', 'shop-frontend', -1, 'apps/v1'], {
        status: 400,
        code: 'bad_request',
        reason: 'workload.replicas_negative',
      })
      expect(state()).toEqual(before)
    })

    it('rejects an unsupported kind before checking the namespace', async () => {
      const before = state()
      await expectScaleError(['DaemonSet', '', 'prometheus-node-exporter', 2, 'apps/v1'], {
        status: 400,
        code: 'bad_request',
        reason: 'workload.scale_kind',
        params: { kind: 'DaemonSet' },
      })
      expect(state()).toEqual(before)
    })

    it('rejects a namespaced custom resource without a namespace', async () => {
      const before = state()
      await expectScaleError(['Rollout', '', 'shop-checkout', 2, 'argoproj.io/v1alpha1'], {
        status: 400,
        code: 'bad_request',
        reason: 'resource.namespaced_kind',
        params: { kind: 'Rollout' },
      })
      expect(state()).toEqual(before)
    })
  })
})
