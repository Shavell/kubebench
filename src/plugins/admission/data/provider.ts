import type { AdmissionOverview, PolicyDetail } from './types'

/** The admission plugin's data capability (mock and live implement it). */
export interface AdmissionProvider {
  getOverview(): Promise<AdmissionOverview>
  /** One policy; `namespace` only for namespaced kinds (Kyverno Policies). */
  getPolicy(group: string, resource: string, name: string, namespace?: string): Promise<PolicyDetail>
}
