import { definePluginData } from '@/data/pluginData'
import { NS } from '../i18n'
import { liveAdmission } from './live'
import { mockAdmission } from './mock'

/** The admission data capability for the boot data mode (live never falls back to mock). */
export const admissionData = definePluginData(NS, { mock: mockAdmission, live: liveAdmission })
