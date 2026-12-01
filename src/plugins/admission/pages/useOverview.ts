import { useState } from 'react'
import { usePluginQuery } from '@/data/pluginData'
import { admissionData } from '../data'
import { overviewTopics } from '../model/topics'

/**
 * The admission overview, re-read on live updates of the webhooks and of
 * the resources of every engine the cluster serves; those topics are known
 * once the overview was read the first time.
 */
export function useOverview() {
  const [topics, setTopics] = useState<string[]>(() => overviewTopics(null))
  return usePluginQuery(
    () =>
      admissionData().getOverview().then((o) => {
        const next = overviewTopics(o)
        setTopics((prev) => (prev.join() === next.join() ? prev : next))
        return o
      }),
    [],
    { topics },
  )
}
