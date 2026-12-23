import { act, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { useSettingsStore } from '@/core/store/settingsStore'
import { renderWithApp } from '@/test/render'
import { NodeMetricsPage } from './NodeMetricsPage'

it('asks for the series again when the metrics source changes', async () => {
  const nodeSeries = vi.fn().mockResolvedValue([])
  renderWithApp(<NodeMetricsPage tab={{ id: 'node:a', title: 'a', kind: 'node-metrics', props: { node: 'a' } }} />, {
    providers: { metrics: { nodeSeries } },
  })
  await waitFor(() => expect(nodeSeries).toHaveBeenCalledTimes(4))
  act(() => useSettingsStore.getState().set('metricsSource', 'prometheus'))
  await waitFor(() => expect(nodeSeries).toHaveBeenCalledTimes(8))
})
