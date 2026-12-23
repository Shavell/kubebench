import { dataMode, dataModeFromInfo, setDataMode } from '@/data/mode'
import type { DataProviders } from '@/data/providers'
import type { ServerInfo } from '@/data/types'

/** The providers a session refresh reads and updates. */
export type SessionProviders = Pick<DataProviders, 'session' | 'updateCapabilities'>

/**
 * Takes over fresh session facts (GET /api/info): first the capability
 * gates of the live providers, then the data mode that the status bar and
 * permission gates read, so a view that re-renders sees both.
 */
export function applySession(info: ServerInfo, providers: Pick<DataProviders, 'updateCapabilities'>): void {
  // Only live providers are gated by capabilities.
  if (dataMode.mode === 'live' && info.capabilities) providers.updateCapabilities?.(info.capabilities)
  setDataMode(dataModeFromInfo(dataMode.mode, info))
}

/**
 * Re-reads the session facts (GET /api/info) after a change to the active
 * cluster that does not switch clusters — a rename, a new environment or
 * read-only flag, a new credential — so the status bar, permission gates
 * and capability gates follow without a reload.
 */
export async function refreshSession(providers: SessionProviders): Promise<void> {
  applySession(await providers.session.info(), providers)
}
