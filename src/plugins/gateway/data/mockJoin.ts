import { namesGateway } from '../model/text.ts'
import type { GatewayRoute } from './types.ts'

/**
 * Joins of the demo Gateway API data, derived the way the backend
 * derives them: routes attached to a Gateway, backend Services that
 * exist, and namespace filters.
 */

/** A copy of the route with every Service backend checked against `services`. */
export function resolved(route: GatewayRoute, services: { namespace: string; name: string }[]): GatewayRoute {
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

/** Whether one of the route's parents is the Gateway namespace/name. */
export const names = (r: GatewayRoute, namespace: string, name: string): boolean =>
  r.parents.some((p) => namesGateway(p, namespace, name))

/** The items of `namespace`, or all of them when it is undefined or empty. */
export const inNamespace = <T extends { namespace: string }>(items: T[], namespace?: string): T[] =>
  namespace ? items.filter((i) => i.namespace === namespace) : items
