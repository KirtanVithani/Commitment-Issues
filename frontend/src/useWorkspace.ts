import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type MapResponse, type Progress } from './api'

/** While files are still being read, redraw at this pace instead of on every file. */
const LIVE_INTERVAL = 600

const IDLE: Progress = { state: 'scanning', done: 0, total: 0, millis: 0, revision: -1 }

/** Keeps the map in step with the server, fetching at most one update at a time. */
export function useWorkspace() {
  const [data, setData] = useState<MapResponse | null>(null)
  const [progress, setProgress] = useState<Progress>(IDLE)
  const [offline, setOffline] = useState(false)
  const revision = useRef(-1)
  const active = useRef<Promise<void> | null>(null)
  const again = useRef(false)
  const lastLive = useRef(0)

  const refresh = useCallback((): Promise<void> => {
    if (active.current) {
      again.current = true
      return active.current
    }
    const load = async () => {
      do {
        again.current = false
        const next = await api.map(revision.current)
        if (next) {
          revision.current = next.revision
          setData(next)
        }
      } while (again.current)
    }
    active.current = load().finally(() => (active.current = null))
    return active.current
  }, [])

  useEffect(() => {
    const events = new EventSource('/api/events')
    events.onmessage = (event) => {
      const next = JSON.parse(event.data) as Progress
      setOffline(false)
      setProgress(next)
      if (next.revision === revision.current) return
      if (next.state === 'analyzing') {
        if (performance.now() - lastLive.current < LIVE_INTERVAL) return
        lastLive.current = performance.now()
      }
      refresh().catch(() => {})
    }
    events.onerror = () => setOffline(true)
    return () => events.close()
  }, [refresh])

  return { data, progress, offline, refresh }
}
