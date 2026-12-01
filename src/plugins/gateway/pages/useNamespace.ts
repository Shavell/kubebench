import { ALL_NAMESPACES, useContextStore } from '@/core/store/contextStore'

/** The global namespace filter: a namespace, or undefined for all namespaces. */
export function useNamespace(): string | undefined {
  const namespace = useContextStore((s) => s.namespace)
  return namespace === ALL_NAMESPACES ? undefined : namespace
}
