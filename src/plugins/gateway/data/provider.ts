import type {
  BackendTLSPolicy,
  Gateway,
  GatewayClass,
  GatewayDetail,
  GatewayKind,
  GatewayRoute,
  ReferenceGrant,
} from './types'

/**
 * The Gateway API plugin's data capability (mock and live implement it).
 * `namespace` undefined means all namespaces. Kinds the cluster does not
 * serve reject with `capability_unavailable`.
 */
export interface GatewayProvider {
  listKinds(): Promise<GatewayKind[]>
  listGatewayClasses(): Promise<GatewayClass[]>
  listGateways(namespace?: string): Promise<Gateway[]>
  getGateway(namespace: string, name: string): Promise<GatewayDetail>
  /** Routes of every served route kind, or of one (`resource`, e.g. "httproutes"). */
  listRoutes(namespace?: string, resource?: string): Promise<GatewayRoute[]>
  getRoute(resource: string, namespace: string, name: string): Promise<GatewayRoute>
  listReferenceGrants(namespace?: string): Promise<ReferenceGrant[]>
  listBackendTLSPolicies(namespace?: string): Promise<BackendTLSPolicy[]>
}
