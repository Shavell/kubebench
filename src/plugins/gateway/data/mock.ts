import { ApiError } from '@/data/apiClient'
import { reasonError } from '@/data/reasonError'
import { delay, delayReject } from '@/data/mock/delay'
import { services } from '@/data/mock/mockCluster'
import type { GatewayProvider } from './provider'
import type {
  BackendTLSPolicy,
  Gateway,
  GatewayClass,
  GatewayCondition,
  GatewayDetail,
  GatewayKind,
  GatewayRoute,
  ReferenceGrant,
  RouteBackend,
  RouteParent,
} from './types'

/**
 * Deterministic demo Gateway API (design §0): one GatewayClass, a public
 * Gateway in `shop` with HTTP and HTTPS listeners and an internal one in
 * `monitoring` that is not programmed yet; an HTTPRoute with a missing
 * canary backend, a GRPCRoute a listener refused, a route still waiting
 * for its controller, a ReferenceGrant and a BackendTLSPolicy. Attached
 * route counts and backend Services are derived like the backend does.
 */

const GROUP = 'gateway.networking.k8s.io'
const CONTROLLER = 'gateway.example.com/controller'

const KINDS: GatewayKind[] = [
  { resource: 'gatewayclasses', kind: 'GatewayClass', apiVersion: `${GROUP}/v1`, namespaced: false, route: false },
  { resource: 'gateways', kind: 'Gateway', apiVersion: `${GROUP}/v1`, namespaced: true, route: false },
  { resource: 'httproutes', kind: 'HTTPRoute', apiVersion: `${GROUP}/v1`, namespaced: true, route: true },
  { resource: 'grpcroutes', kind: 'GRPCRoute', apiVersion: `${GROUP}/v1`, namespaced: true, route: true },
  { resource: 'referencegrants', kind: 'ReferenceGrant', apiVersion: `${GROUP}/v1beta1`, namespaced: true, route: false },
  { resource: 'backendtlspolicies', kind: 'BackendTLSPolicy', apiVersion: `${GROUP}/v1`, namespaced: true, route: false },
]

const cond = (type: string, status: string, reason = '', message = ''): GatewayCondition => ({ type, status, reason, message })

const CLASSES: Omit<GatewayClass, 'gateways'>[] = [
  {
    name: 'example', controller: CONTROLLER, description: 'Shared edge proxy',
    accepted: 'True', conditions: [cond('Accepted', 'True', 'Accepted')], age: '45d',
  },
]

const GATEWAYS: Omit<Gateway, 'routes'>[] = [
  {
    namespace: 'shop', name: 'shop-gateway', class: 'example', addresses: ['203.0.113.50'],
    accepted: 'True', programmed: 'True', attachedRoutes: 2, age: '45d',
    conditions: [cond('Accepted', 'True', 'Accepted'), cond('Programmed', 'True', 'Programmed')],
    listeners: [
      {
        name: 'http', protocol: 'HTTP', port: 80, hostname: '', tlsMode: '', certificateRefs: [],
        allowedRoutes: 'All', allowedKinds: [], attachedRoutes: 1, programmed: 'True',
        conditions: [cond('Accepted', 'True', 'Accepted'), cond('Programmed', 'True', 'Programmed'), cond('ResolvedRefs', 'True', 'ResolvedRefs')],
      },
      {
        name: 'https', protocol: 'HTTPS', port: 443, hostname: '*.example.com', tlsMode: 'Terminate',
        certificateRefs: ['Secret/shop-tls'], allowedRoutes: 'Same', allowedKinds: ['HTTPRoute'], attachedRoutes: 1,
        programmed: 'True',
        conditions: [cond('Accepted', 'True', 'Accepted'), cond('Programmed', 'True', 'Programmed'), cond('ResolvedRefs', 'True', 'ResolvedRefs')],
      },
    ],
  },
  {
    namespace: 'monitoring', name: 'internal-gateway', class: 'example', addresses: [],
    accepted: 'True', programmed: 'False', attachedRoutes: 0, age: '2h',
    conditions: [cond('Accepted', 'True', 'Accepted'), cond('Programmed', 'False', 'AddressNotAssigned', 'No addresses have been assigned to the Gateway')],
    listeners: [
      {
        name: 'web', protocol: 'HTTP', port: 8080, hostname: '', tlsMode: '', certificateRefs: [],
        allowedRoutes: 'Same', allowedKinds: [], attachedRoutes: 0, programmed: 'False',
        conditions: [cond('Programmed', 'False', 'Pending')],
      },
    ],
  },
]

function parent(namespace: string, name: string, sectionName: string, accepted: RouteParent['accepted'], resolvedRefs: RouteParent['resolvedRefs'], reason = '', message = ''): RouteParent {
  return {
    group: GROUP, kind: 'Gateway', namespace, name, sectionName,
    controller: accepted ? CONTROLLER : '', accepted, resolvedRefs, reason, message,
  }
}

function service(namespace: string, name: string, port: number, weight?: number): RouteBackend {
  return { group: '', kind: 'Service', namespace, name, port, weight, service: true, exists: null }
}

const ROUTES: GatewayRoute[] = [
  {
    resource: 'httproutes', kind: 'HTTPRoute', apiVersion: `${GROUP}/v1`, namespace: 'shop', name: 'shop-frontend',
    hostnames: ['shop.example.com'], age: '45d', accepted: 'True',
    parents: [
      parent('shop', 'shop-gateway', 'https', 'True', 'False', 'BackendNotFound', 'Service shop/shop-cart-canary not found'),
    ],
    rules: [
      { matches: [{ path: 'PathPrefix /' }], filters: [], backends: [service('shop', 'shop-frontend', 80)] },
      {
        name: 'api',
        matches: [{ path: 'PathPrefix /api', method: 'GET' }, { path: 'PathPrefix /api', headers: ['x-canary=true'] }],
        filters: ['RequestHeaderModifier'],
        backends: [service('shop', 'shop-cart', 8080, 90), service('shop', 'shop-cart-canary', 8080, 10)],
      },
    ],
  },
  {
    resource: 'httproutes', kind: 'HTTPRoute', apiVersion: `${GROUP}/v1`, namespace: 'shop', name: 'redirect-http',
    hostnames: ['shop.example.com'], age: '45d', accepted: 'True',
    parents: [parent('shop', 'shop-gateway', 'http', 'True', 'True')],
    rules: [{ matches: [], filters: ['RequestRedirect'], backends: [] }],
  },
  {
    resource: 'grpcroutes', kind: 'GRPCRoute', apiVersion: `${GROUP}/v1`, namespace: 'shop', name: 'cart-grpc',
    hostnames: [], age: '12d', accepted: 'False',
    parents: [parent('shop', 'shop-gateway', 'https', 'False', 'True', 'NotAllowedByListeners', 'No listener allows GRPCRoute')],
    rules: [{ matches: [{ method: 'shop.Cart/AddItem' }], filters: [], backends: [service('shop', 'shop-cart', 9000)] }],
  },
  {
    resource: 'httproutes', kind: 'HTTPRoute', apiVersion: `${GROUP}/v1`, namespace: 'monitoring', name: 'prometheus',
    hostnames: [], age: '2h', accepted: '',
    parents: [parent('monitoring', 'internal-gateway', '', '', '')],
    rules: [{ matches: [{ path: 'PathPrefix /' }], filters: [], backends: [service('monitoring', 'prometheus-server', 9090)] }],
  },
]

const GRANTS: ReferenceGrant[] = [
  {
    namespace: 'shop', name: 'allow-monitoring-routes', age: '30d',
    from: [{ group: GROUP, kind: 'HTTPRoute', namespace: 'monitoring' }],
    to: [{ group: '', kind: 'Service', name: '' }],
  },
]

const TLS_POLICIES: BackendTLSPolicy[] = [
  {
    namespace: 'shop', name: 'shop-cart-tls', age: '12d', hostname: 'shop-cart.shop.svc',
    targets: [{ group: '', kind: 'Service', namespace: 'shop', name: 'shop-cart', sectionName: '' }],
    caCertificateRefs: ['ConfigMap/shop-ca'], wellKnownCACertificates: '', accepted: 'True',
    ancestors: [parent('shop', 'shop-gateway', '', 'True', 'True')],
  },
]

/** A copy of the route with every Service backend checked against the mock Services. */
function resolved(route: GatewayRoute): GatewayRoute {
  return {
    ...route,
    rules: route.rules.map((rule) => ({
      ...rule,
      backends: rule.backends.map((b) =>
        b.service ? { ...b, exists: services.some((s) => s.namespace === b.namespace && s.name === b.name) } : b,
      ),
    })),
  }
}

const names = (r: GatewayRoute, namespace: string, name: string) =>
  r.parents.some((p) => p.group === GROUP && p.kind === 'Gateway' && p.namespace === namespace && p.name === name)

function withRoutes(g: Omit<Gateway, 'routes'>): Gateway {
  return { ...g, routes: ROUTES.filter((r) => names(r, g.namespace, g.name)).length }
}

const inNamespace = <T extends { namespace: string }>(items: T[], namespace?: string) =>
  namespace ? items.filter((i) => i.namespace === namespace) : items

const notFound = (resource: string, name: string) => new ApiError(404, 'kubernetes', `${resource}.${GROUP} "${name}" not found`)

export function mockGateway(): GatewayProvider {
  return {
    listKinds: () => delay(KINDS),
    listGatewayClasses: () =>
      delay(CLASSES.map((c) => ({ ...c, gateways: GATEWAYS.filter((g) => g.class === c.name).length }))),
    listGateways: (namespace) => delay(inNamespace(GATEWAYS, namespace).map(withRoutes)),
    getGateway: (namespace, name) => {
      const g = GATEWAYS.find((x) => x.namespace === namespace && x.name === name)
      if (!g) return delayReject(notFound('gateways', name))
      const detail: GatewayDetail = { ...withRoutes(g), routeList: ROUTES.filter((r) => names(r, namespace, name)).map(resolved) }
      return delay(detail)
    },
    listRoutes: (namespace, resource) => {
      if (resource && !KINDS.some((k) => k.route && k.resource === resource)) {
        return delayReject(reasonError(503, 'capability_unavailable', 'gateway.not_served', { resource, group: GROUP }))
      }
      return delay(inNamespace(ROUTES, namespace).filter((r) => !resource || r.resource === resource).map(resolved))
    },
    getRoute: (resource, namespace, name) => {
      const r = ROUTES.find((x) => x.resource === resource && x.namespace === namespace && x.name === name)
      return r ? delay(resolved(r)) : delayReject(notFound(resource, name))
    },
    listReferenceGrants: (namespace) => delay(inNamespace(GRANTS, namespace)),
    listBackendTLSPolicies: (namespace) => delay(inNamespace(TLS_POLICIES, namespace)),
  }
}
