import type { PluginApi } from '@/data/pluginData'
import type { GatewayProvider } from './provider'
import type {
  BackendTLSPolicy,
  Gateway,
  GatewayClass,
  GatewayDetail,
  GatewayKind,
  GatewayRoute,
  ReferenceGrant,
} from './types'

const seg = encodeURIComponent

/** The gateway backend plugin (/api/plugins/gateway). */
export function liveGateway(api: PluginApi): GatewayProvider {
  return {
    listKinds: () => api.get<GatewayKind[]>('/kinds'),
    listGatewayClasses: () => api.get<GatewayClass[]>('/gatewayclasses'),
    listGateways: (namespace) => api.get<Gateway[]>('/gateways', { ns: namespace }),
    getGateway: (namespace, name) => api.get<GatewayDetail>(`/gateways/${seg(namespace)}/${seg(name)}`),
    listRoutes: (namespace, resource) => api.get<GatewayRoute[]>('/routes', { ns: namespace, resource }),
    getRoute: (resource, namespace, name) =>
      api.get<GatewayRoute>(`/routes/${seg(resource)}/${seg(namespace)}/${seg(name)}`),
    listReferenceGrants: (namespace) => api.get<ReferenceGrant[]>('/referencegrants', { ns: namespace }),
    listBackendTLSPolicies: (namespace) => api.get<BackendTLSPolicy[]>('/backendtlspolicies', { ns: namespace }),
  }
}
