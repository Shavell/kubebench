import { definePluginData } from '@/data/pluginData'
import { NS } from '../i18n'
import { liveGateway } from './live'
import { mockGateway } from './mock'

/** The Gateway API data capability for the boot data mode (live never falls back to mock). */
export const gatewayData = definePluginData(NS, { mock: mockGateway, live: liveGateway })
