import type { PluginApi } from '@/data/pluginData'
import type { AdmissionProvider } from './provider'
import type { AdmissionOverview, PolicyDetail } from './types'

const seg = encodeURIComponent

/** The admission backend plugin (/api/plugins/admission). */
export function liveAdmission(api: PluginApi): AdmissionProvider {
  return {
    getOverview: () => api.get<AdmissionOverview>('/overview'),
    getPolicy: (group, resource, name, namespace) =>
      api.get<PolicyDetail>(`/policies/${seg(group)}/${seg(resource)}/${seg(name)}`, { ns: namespace }),
  }
}
