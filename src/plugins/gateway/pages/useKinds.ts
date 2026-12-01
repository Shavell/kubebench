import { usePluginQuery } from '@/data/pluginData'
import { gatewayData } from '../data'
import type { GatewayKind } from '../data/types'
import { GATEWAY_GROUP, topicOf } from '../model/text'

/** The Gateway API resources the cluster serves (re-read when a CRD changes). */
export function useKinds() {
  return usePluginQuery(() => gatewayData().listKinds(), [], { topics: ['customresourcedefinitions.apiextensions.k8s.io'] })
}

/** The apiVersion a served resource is read at (v1 until the kinds are known). */
export function apiVersionOf(kinds: GatewayKind[] | null, resource: string): string {
  return kinds?.find((k) => k.resource === resource)?.apiVersion ?? `${GATEWAY_GROUP}/v1`
}

/** Live-update topics of `resources` plus every served route resource. */
export function topicsWithRoutes(kinds: GatewayKind[] | null, resources: string[]): string[] {
  return [...resources, ...(kinds ?? []).filter((k) => k.route).map((k) => k.resource)].map(topicOf)
}
