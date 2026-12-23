/** Shapes of the gateway backend plugin (/api/plugins/gateway), matching its JSON. */

/** A condition status: "True", "False", "Unknown", or "" when none was reported. */
export type ConditionStatus = 'True' | 'False' | 'Unknown' | ''

export interface GatewayCondition {
  type: string
  status: string
  reason: string
  message: string
}

/** A Gateway API resource the cluster serves (GET /kinds). */
export interface GatewayKind {
  resource: string
  kind: string
  apiVersion: string
  namespaced: boolean
  route: boolean
}

export interface GatewayClass {
  name: string
  controller: string
  description: string
  accepted: ConditionStatus
  conditions: GatewayCondition[]
  /** The Gateways of this class; null (unknown) when they could not be listed. */
  gateways: number | null
  age: string
}

export interface GatewayListener {
  name: string
  protocol: string
  port: number
  hostname: string
  tlsMode: string
  certificateRefs: string[]
  /** allowedRoutes.namespaces.from: Same (default), All or Selector. */
  allowedRoutes: string
  allowedKinds: string[]
  attachedRoutes: number
  programmed: ConditionStatus
  conditions: GatewayCondition[]
}

export interface Gateway {
  namespace: string
  name: string
  class: string
  addresses: string[]
  listeners: GatewayListener[]
  accepted: ConditionStatus
  programmed: ConditionStatus
  conditions: GatewayCondition[]
  /** As reported by the controller (sum over the listeners). */
  attachedRoutes: number
  /** Routes whose parentRefs name this Gateway, accepted or not; null (unknown) when they could not be listed. */
  routes: number | null
  age: string
}

export interface GatewayDetail extends Gateway {
  routeList: GatewayRoute[]
}

/** A parentRef with defaults filled in (group, kind Gateway, the route's namespace). */
export interface ParentRef {
  group: string
  kind: string
  namespace: string
  name: string
  sectionName: string
  port?: number
}

/** A parent and what its controller reported about the route. */
export interface RouteParent extends ParentRef {
  controller: string
  accepted: ConditionStatus
  resolvedRefs: ConditionStatus
  reason: string
  message: string
}

export interface RouteMatch {
  path?: string
  method?: string
  headers?: string[]
  queryParams?: string[]
}

export interface RouteBackend {
  group: string
  kind: string
  namespace: string
  name: string
  port?: number
  weight?: number
  /** A core Service. */
  service: boolean
  /** Whether the Service exists; null when that could not be checked. */
  exists: boolean | null
}

export interface RouteRule {
  name?: string
  matches: RouteMatch[]
  filters: string[]
  backends: RouteBackend[]
}

/** An HTTPRoute, GRPCRoute, TLSRoute, TCPRoute or UDPRoute. */
export interface GatewayRoute {
  resource: string
  kind: string
  apiVersion: string
  namespace: string
  name: string
  hostnames: string[]
  parents: RouteParent[]
  rules: RouteRule[]
  /** True when every parent accepted it, False when any refused, Unknown otherwise, "" while none reported. */
  accepted: ConditionStatus
  age: string
}

export interface ReferenceGrant {
  namespace: string
  name: string
  from: { group: string; kind: string; namespace: string }[]
  to: { group: string; kind: string; name: string }[]
  age: string
}

export interface BackendTLSPolicy {
  namespace: string
  name: string
  targets: ParentRef[]
  hostname: string
  caCertificateRefs: string[]
  wellKnownCACertificates: string
  ancestors: RouteParent[]
  accepted: ConditionStatus
  age: string
}
